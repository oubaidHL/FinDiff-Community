// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Postgres logical decoding through the built-in "test_decoding" plugin. It is
// shipped with every server (no extension to install) and, read through the
// pg_logical_slot_* SQL functions, needs no replication-protocol client. Its
// text format is not a stable API, so this parser accepts only what it fully
// understands and the caller treats anything else as "cannot trust the feed,
// do a full scan".
//
//	table public.loans: INSERT: id[integer]:1 note[text]:'it''s'
//	table public.loans: UPDATE: old-key: id[integer]:1 new-tuple: id[integer]:2 note[text]:'x'
//	table public.loans: UPDATE: id[integer]:1 note[text]:'x'
//	table public.loans: DELETE: id[integer]:1
//	table public.loans: DELETE: (no-tuple-data)
//	table public.loans: TRUNCATE: (no-flags)

type walValue struct {
	Type      string
	Raw       string
	Null      bool
	Unchanged bool // an out-of-line (TOAST) value that was not rewritten
}

type walChange struct {
	Table    string // schema.table, identifiers unquoted
	Op       string // INSERT, UPDATE, DELETE, TRUNCATE
	NewTuple map[string]walValue
	OldKey   map[string]walValue // the key before an UPDATE that changed it, or the key of a DELETE
	NoTuple  bool                // a DELETE that carries no key (REPLICA IDENTITY NOTHING)
}

var errNotAChange = errors.New("not a table change line")

// parseWalLine parses one line of test_decoding output. Lines that are not row
// changes (BEGIN, COMMIT) return errNotAChange.
func parseWalLine(line string) (*walChange, error) {
	if !strings.HasPrefix(line, "table ") {
		return nil, errNotAChange
	}
	p := &walParser{s: line, i: len("table ")}
	return p.parse()
}

type walParser struct {
	s string
	i int
}

func (p *walParser) eof() bool { return p.i >= len(p.s) }

func (p *walParser) skipSpaces() {
	for !p.eof() && p.s[p.i] == ' ' {
		p.i++
	}
}

// ident reads a possibly double-quoted identifier ("" is a literal quote).
func (p *walParser) ident() (string, error) {
	if p.eof() {
		return "", errors.New("identifier expected")
	}
	if p.s[p.i] != '"' {
		start := p.i
		for !p.eof() && !strings.ContainsRune(`.:[ `, rune(p.s[p.i])) {
			p.i++
		}
		if p.i == start {
			return "", errors.New("empty identifier")
		}
		return p.s[start:p.i], nil
	}
	p.i++
	var sb strings.Builder
	for !p.eof() {
		c := p.s[p.i]
		if c == '"' {
			if p.i+1 < len(p.s) && p.s[p.i+1] == '"' {
				sb.WriteByte('"')
				p.i += 2
				continue
			}
			p.i++
			return sb.String(), nil
		}
		sb.WriteByte(c)
		p.i++
	}
	return "", errors.New("unterminated quoted identifier")
}

func (p *walParser) parse() (*walChange, error) {
	schema, err := p.ident()
	if err != nil {
		return nil, fmt.Errorf("table name: %w", err)
	}
	if p.eof() || p.s[p.i] != '.' {
		return nil, errors.New("expected schema.table")
	}
	p.i++
	table, err := p.ident()
	if err != nil {
		return nil, fmt.Errorf("table name: %w", err)
	}
	ch := &walChange{Table: schema + "." + table}
	if !strings.HasPrefix(p.s[p.i:], ": ") {
		return nil, errors.New("expected ': ' after the table name")
	}
	p.i += 2
	colon := strings.Index(p.s[p.i:], ":")
	if colon < 0 {
		return nil, errors.New("operation expected")
	}
	ch.Op = p.s[p.i : p.i+colon]
	p.i += colon + 1
	p.skipSpaces()

	switch ch.Op {
	case "TRUNCATE":
		return ch, nil
	case "INSERT":
		ch.NewTuple, err = p.tuple()
		return ch, err
	case "DELETE":
		if strings.HasPrefix(p.s[p.i:], "(no-tuple-data)") {
			ch.NoTuple = true
			return ch, nil
		}
		ch.OldKey, err = p.tuple()
		return ch, err
	case "UPDATE":
		if strings.HasPrefix(p.s[p.i:], "old-key:") {
			p.i += len("old-key:")
			p.skipSpaces()
			if ch.OldKey, err = p.tupleUntil("new-tuple:"); err != nil {
				return nil, err
			}
			p.skipSpaces()
			if !strings.HasPrefix(p.s[p.i:], "new-tuple:") {
				return nil, errors.New("new-tuple expected after old-key")
			}
			p.i += len("new-tuple:")
			p.skipSpaces()
		}
		ch.NewTuple, err = p.tuple()
		return ch, err
	default:
		return nil, fmt.Errorf("unknown operation %q", ch.Op)
	}
}

func (p *walParser) tuple() (map[string]walValue, error) { return p.tupleUntil("") }

// tupleUntil reads "col[type]:value" items until the end of the line or the marker.
func (p *walParser) tupleUntil(marker string) (map[string]walValue, error) {
	out := map[string]walValue{}
	for {
		p.skipSpaces()
		if p.eof() || (marker != "" && strings.HasPrefix(p.s[p.i:], marker)) {
			return out, nil
		}
		name, err := p.ident()
		if err != nil {
			return nil, fmt.Errorf("column name: %w", err)
		}
		if p.eof() || p.s[p.i] != '[' {
			return nil, fmt.Errorf("column %q: type expected", name)
		}
		p.i++
		// The type may itself contain brackets (integer[]), so it ends at the "]:" that starts the value.
		end := strings.Index(p.s[p.i:], "]:")
		if end < 0 {
			return nil, fmt.Errorf("column %q: unterminated type", name)
		}
		v := walValue{Type: p.s[p.i : p.i+end]}
		p.i += end + 2
		if err := p.value(&v); err != nil {
			return nil, fmt.Errorf("column %q: %w", name, err)
		}
		out[name] = v
	}
}

func (p *walParser) value(v *walValue) error {
	if p.eof() {
		return errors.New("value expected")
	}
	if p.s[p.i] == '\'' {
		p.i++
		var sb strings.Builder
		for !p.eof() {
			c := p.s[p.i]
			if c == '\'' {
				if p.i+1 < len(p.s) && p.s[p.i+1] == '\'' {
					sb.WriteByte('\'')
					p.i += 2
					continue
				}
				p.i++
				v.Raw = sb.String()
				return nil
			}
			sb.WriteByte(c)
			p.i++
		}
		return errors.New("unterminated string value")
	}
	start := p.i
	for !p.eof() && p.s[p.i] != ' ' {
		p.i++
	}
	tok := p.s[start:p.i]
	switch tok {
	case "null":
		v.Null = true
	case "unchanged-toast-datum":
		v.Unchanged = true
	default:
		v.Raw = tok
	}
	return nil
}

// ---- LSN helpers -------------------------------------------------------------------------------

// parseLSN converts "16/B374D848" to its 64-bit value.
func parseLSN(s string) (int64, error) {
	hi, lo, ok := strings.Cut(strings.TrimSpace(s), "/")
	if !ok {
		return 0, fmt.Errorf("not an LSN: %q", s)
	}
	h, err1 := strconv.ParseUint(hi, 16, 32)
	l, err2 := strconv.ParseUint(lo, 16, 32)
	if err1 != nil || err2 != nil {
		return 0, fmt.Errorf("not an LSN: %q", s)
	}
	return int64(h<<32 | l), nil
}

func formatLSN(n int64) string {
	u := uint64(n)
	return fmt.Sprintf("%X/%X", u>>32, u&0xFFFFFFFF)
}

// keyValue converts a decoded primary-key value into the Go value a query binds, for the
// key types whose text form maps exactly onto what the driver returns on a normal read.
// Anything else is refused so the caller falls back to a full scan instead of guessing.
func keyValue(v walValue) (any, error) {
	if v.Null || v.Unchanged {
		return nil, errors.New("key value is not available")
	}
	switch v.Type {
	case "integer", "bigint", "smallint":
		n, err := strconv.ParseInt(v.Raw, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("integer key %q: %w", v.Raw, err)
		}
		return n, nil
	case "text", "character varying", "uuid":
		return v.Raw, nil
	default:
		return nil, fmt.Errorf("primary-key type %q is not supported by the change feed", v.Type)
	}
}

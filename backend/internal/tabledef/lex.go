// SPDX-License-Identifier: AGPL-3.0-only

package tabledef

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

type kind int

const (
	tWord   kind = iota // an unquoted word
	tName               // a quoted name, without its quotes
	tString             // a string, decoded
	tNumber             // digits, or a hexadecimal or bit literal
	tSymbol             // an operator or punctuation
	tTable              // {{self}} (empty text) or {{t:NAME}}
	tOther              // anything no export writes; never written out
)

type tok struct {
	kind     kind
	text     string
	national bool // N'...'
}

func (t tok) is(word string) bool { return t.kind == tWord && strings.EqualFold(t.text, word) }
func (t tok) sym(s string) bool   { return t.kind == tSymbol && t.text == s }

func isWordStart(r rune) bool {
	return r == '_' || r >= 0x80 && unicode.IsLetter(r) || isASCIILetter(r)
}
func isASCIILetter(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
}
func isWordPart(r rune) bool {
	return isWordStart(r) || r == '$' || r == '#' || r >= '0' && r <= '9'
}

// Longest first. Only operators the engines define themselves.
var symbols = []string{"!~~*", "->>", "#>>", "<=>", "!~*", "~~*", "!~~", "::", "->", "#>", "<=", ">=", "<>", "!=", "||", "&&", "@>", "<@", "@@", "?|", "?&", "!~", "~~", "~*", "<<", ">>",
	"(", ")", "[", "]", ",", ".", "=", "<", ">", "+", "-", "*", "/", "%", "^", "|", "&", "~", "#", "?"}

// lex splits a definition into tokens. Comments are dropped. Only an unfinished
// quote or comment is an error; an unknown character becomes tOther, so that only
// the part it stands in is left out.
func lex(engine, s string) ([]tok, error) {
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return nil, fmt.Errorf("%w (invalid text)", ErrNotUnderstood)
	}
	var out []tok
	for i := 0; i < len(s); {
		rest := s[i:]
		r, size := utf8.DecodeRuneInString(rest)
		switch {
		case unicode.IsSpace(r):
			i += size
		case strings.HasPrefix(rest, "{{self}}"):
			out = append(out, tok{kind: tTable})
			i += len("{{self}}")
		case strings.HasPrefix(rest, "{{t:"):
			// The name is written as it is; what follows it is always " (".
			n := strings.Index(rest, "}} (")
			if n < 0 {
				return nil, fmt.Errorf("%w (unfinished table name)", ErrNotUnderstood)
			}
			out = append(out, tok{kind: tTable, text: rest[4:n]})
			i += n + 2
		case strings.HasPrefix(rest, "--"), strings.HasPrefix(rest, "/*"):
			stop := "\n"
			if rest[0] == '/' {
				stop = "*/"
			}
			n := strings.Index(rest[2:], stop)
			if n < 0 && rest[0] == '-' {
				return out, nil
			}
			if n < 0 {
				return nil, fmt.Errorf("%w (unfinished comment)", ErrNotUnderstood)
			}
			i += 2 + n + len(stop)
		case r == '\'' || r == '"' || r == '`' || r == '[' && (engine == "mssql" || engine == "sqlite"):
			end := byte(r)
			if r == '[' {
				end = ']'
			}
			text, n := quoted(rest, end, engine == "mysql" && r != '`', !(engine == "sqlite" && r == '['))
			if n < 0 {
				return nil, fmt.Errorf("%w (unfinished quote)", ErrNotUnderstood)
			}
			k := tName
			if r == '\'' || r == '"' && engine == "mysql" {
				k = tString
			}
			out = append(out, tok{kind: k, text: text})
			i += n
		case r >= '0' && r <= '9' || r == '.' && len(rest) > 1 && rest[1] >= '0' && rest[1] <= '9':
			n := number(rest)
			next, _ := utf8.DecodeRuneInString(rest[n:])
			if n < len(rest) && isWordPart(next) {
				out = append(out, tok{kind: tOther, text: rest[:n+1]})
				i += n + 1
				continue
			}
			out = append(out, tok{kind: tNumber, text: rest[:n]})
			i += n
		case isWordStart(r):
			n := 0
			for n < len(rest) {
				c, sz := utf8.DecodeRuneInString(rest[n:])
				if !isWordPart(c) {
					break
				}
				n += sz
			}
			word := rest[:n]
			i += n
			if n < len(rest) && rest[n] == '\'' {
				t, used, ok, err := prefixed(engine, word, rest[n:])
				if err != nil {
					return nil, err
				}
				if ok {
					out = append(out, t)
					i += used
					continue
				}
			}
			out = append(out, tok{kind: tWord, text: word})
		default:
			found := false
			for _, sy := range symbols {
				if strings.HasPrefix(rest, sy) {
					out = append(out, tok{kind: tSymbol, text: sy})
					i += len(sy)
					found = true
					break
				}
			}
			if !found {
				out = append(out, tok{kind: tOther, text: string(r)})
				i += size
			}
		}
	}
	return out, nil
}

// quoted decodes a quoted text at the start of s; n is its length, or -1.
func quoted(s string, end byte, backslash, doubled bool) (string, int) {
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		switch {
		case backslash && s[i] == '\\' && i+1 < len(s):
			i++
			switch s[i] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			default:
				b.WriteByte(s[i])
			}
		case s[i] != end:
			b.WriteByte(s[i])
		case doubled && i+1 < len(s) && s[i+1] == end:
			b.WriteByte(end)
			i++
		default:
			return b.String(), i + 1
		}
	}
	return "", -1
}

// prefixed reads literals such as E'..', N'..', X'..' and q'[..]'. ok is false when
// the word is an ordinary one, for example a type name in front of a string.
func prefixed(engine, word, rest string) (t tok, n int, ok bool, err error) {
	bad := fmt.Errorf("%w (unfinished quote)", ErrNotUnderstood)
	w := strings.ToUpper(word)
	switch {
	case engine == "postgres" && w == "E":
		s, n := quoted(rest, '\'', true, true)
		if n < 0 {
			return t, 0, false, bad
		}
		return tok{kind: tString, text: s}, n, true, nil
	case w == "N" && engine != "sqlite" && engine != "postgres":
		s, n := quoted(rest, '\'', engine == "mysql", true)
		if n < 0 {
			return t, 0, false, bad
		}
		return tok{kind: tString, text: s, national: true}, n, true, nil
	case (w == "X" || w == "B") && engine != "mssql" && engine != "oracle":
		s, n := quoted(rest, '\'', false, false)
		if n < 0 {
			return t, 0, false, bad
		}
		digits := "01"
		if w == "X" {
			digits = "0123456789abcdefABCDEF"
		}
		if strings.Trim(s, digits) != "" {
			return tok{kind: tOther, text: word}, n, true, nil
		}
		return tok{kind: tNumber, text: w + "'" + s + "'"}, n, true, nil
	case engine == "oracle" && (w == "Q" || w == "NQ"):
		if len(rest) < 4 {
			return t, 0, false, bad
		}
		open, size := utf8.DecodeRuneInString(rest[1:])
		end := string(open)
		if i := strings.IndexRune("[{(<", open); i >= 0 {
			end = "]})>"[i : i+1]
		}
		m := strings.Index(rest[1+size:], end+"'")
		if m < 0 {
			return t, 0, false, bad
		}
		return tok{kind: tString, text: rest[1+size : 1+size+m], national: w == "NQ"}, 1 + size + m + len(end) + 1, true, nil
	}
	return t, 0, false, nil
}

func number(s string) int {
	digits := func(i int, set string) int {
		for i < len(s) && strings.IndexByte(set, s[i]) >= 0 {
			i++
		}
		return i
	}
	const dec = "0123456789"
	if len(s) > 2 && s[0] == '0' && (s[1] == 'x' || s[1] == 'X') {
		return digits(2, dec+"abcdefABCDEF")
	}
	i := digits(0, dec)
	if i < len(s) && s[i] == '.' {
		i = digits(i+1, dec)
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		if k := digits(j, dec); k > j {
			i = k
		}
	}
	return i
}

// writeString writes a string literal so that it reads the same whatever the
// server's setting for backslashes is; at worst they are doubled, never an end quote.
func writeString(engine string, t tok) string {
	s := strings.ReplaceAll(t.text, "'", "''")
	prefix := ""
	if strings.Contains(s, `\`) {
		switch engine {
		case "mysql":
			s = strings.ReplaceAll(s, `\`, `\\`)
		case "postgres":
			prefix, s = "E", strings.ReplaceAll(s, `\`, `\\`)
		}
	}
	if t.national && engine != "mysql" {
		prefix = "N"
	}
	return prefix + "'" + s + "'"
}

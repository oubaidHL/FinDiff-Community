// SPDX-License-Identifier: AGPL-3.0-only

// Package dumpfmt reads and writes the engine-neutral FinDiff dump stream.
//
// A dump is gzip-compressed NDJSON, one record per line:
//
//	{"t":"header","format":1,"engine":"postgres","database":"prod","created_at":"..."}
//	{"t":"table","name":"public.loans","columns":[{"name":"id","type":"integer","pk":true},...]}
//	{"t":"row","v":[1,"alice",{"$t":"2026-01-02T03:04:05Z"}]}
//	{"t":"end","name":"public.loans","rows":12345}
//	...
//	{"t":"trailer","tables":3,"rows":99999}
//
// Rows are positional arrays (column order from the table record) rather than
// objects, which is both smaller and unambiguous. The trailer is what makes a
// dump complete: a stream that stops before it, or whose per-table row counts
// disagree with the end records, is rejected instead of being half-imported.
//
// Values that JSON cannot carry faithfully are tagged objects: {"$t":...} time,
// {"$b":...} base64 bytes, {"$f":...} NaN/Inf, {"$j":...} structured JSON that
// the driver returned decoded. Integers are written as JSON numbers and read
// back exactly (no float64 round trip), so int64 keys survive.
package dumpfmt

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/networkini/findiff/backend/internal/adapters/common"
)

const FormatVersion = 1

var (
	ErrIncomplete = errors.New("dump is incomplete: the end-of-dump marker is missing")
	ErrCorrupt    = errors.New("dump is corrupt")
)

type Header struct {
	Format    int       `json:"format"`
	Engine    string    `json:"engine"`
	Database  string    `json:"database"`
	CreatedAt time.Time `json:"created_at"`
	// Anonymized marks a dump whose personal data was replaced at export; Template names the rule set.
	Anonymized bool   `json:"anonymized,omitempty"`
	Template   string `json:"template,omitempty"`
}

type Column struct {
	Name string `json:"name"`
	Type string `json:"type"`
	PK   bool   `json:"pk,omitempty"`
}

// Definition is the source engine's own description of one table, captured at
// export so an import can create the table when it is missing. It is optional:
// dumps written before it existed, or tables whose definition could not be read,
// simply have none.
//
// The statements are written for the engine named in the header. An import never
// runs them: package tabledef reads them into data and writes its own SQL. Table names inside them are tokens so a
// definition can be created under another schema or database name:
// {{self}} is the table itself and {{t:NAME}} another table of the same dump,
// where NAME is that table's name in the dump.
type Definition struct {
	Create string   `json:"create"`
	After  []string `json:"after,omitempty"` // indexes and foreign keys, run once all tables are loaded
}

// ---- value encoding --------------------------------------------------------

// IsBinaryType reports whether a native column type holds raw bytes. Drivers
// such as MySQL return text columns as []byte too, so the column type decides
// whether bytes are text (written as a plain string) or binary (base64).
func IsBinaryType(t string) bool {
	t = strings.ToLower(t)
	for _, k := range []string{"blob", "binary", "bytea", "raw", "image", "uniqueidentifier"} {
		if strings.Contains(t, k) {
			return true
		}
	}
	return false
}

// Encode turns a driver value into something encoding/json writes faithfully.
func Encode(v any, colType string) any {
	switch x := v.(type) {
	case nil:
		return nil
	case int:
		return int64(x)
	case int8:
		return int64(x)
	case int16:
		return int64(x)
	case int32:
		return int64(x)
	case int64:
		return x
	case uint:
		return uint64(x)
	case uint8:
		return uint64(x)
	case uint16:
		return uint64(x)
	case uint32:
		return uint64(x)
	case uint64:
		return x
	case float32:
		return Encode(float64(x), colType)
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return map[string]any{"$f": strconv.FormatFloat(x, 'g', -1, 64)}
		}
		return x
	case bool:
		return x
	case string:
		if !utf8.ValidString(x) {
			return map[string]any{"$b": base64.StdEncoding.EncodeToString([]byte(x))}
		}
		return x
	case []byte:
		if IsBinaryType(colType) || !utf8.Valid(x) {
			return map[string]any{"$b": base64.StdEncoding.EncodeToString(x)}
		}
		return string(x)
	case common.TextTime:
		return x.Text
	case time.Time:
		return map[string]any{"$t": x.UTC().Format(time.RFC3339Nano)}
	case json.RawMessage:
		return map[string]any{"$j": json.RawMessage(x)}
	default:
		if b, err := json.Marshal(x); err == nil && (b[0] == '{' || b[0] == '[') {
			return map[string]any{"$j": json.RawMessage(b)}
		}
		return fmt.Sprint(x)
	}
}

// Decode is the inverse of Encode, producing values database/sql drivers accept.
func Decode(v any) any {
	switch x := v.(type) {
	case json.Number:
		if i, err := strconv.ParseInt(string(x), 10, 64); err == nil {
			return i
		}
		if u, err := strconv.ParseUint(string(x), 10, 64); err == nil {
			return u
		}
		f, _ := strconv.ParseFloat(string(x), 64)
		return f
	case map[string]any:
		if s, ok := x["$t"].(string); ok {
			if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
				return t
			}
			return s
		}
		if s, ok := x["$b"].(string); ok {
			if b, err := base64.StdEncoding.DecodeString(s); err == nil {
				return b
			}
		}
		if s, ok := x["$f"].(string); ok {
			f, _ := strconv.ParseFloat(s, 64)
			return f
		}
		if raw, ok := x["$j"]; ok {
			b, _ := json.Marshal(raw)
			return string(b)
		}
		b, _ := json.Marshal(x)
		return string(b)
	default:
		return v
	}
}

// ---- writer -----------------------------------------------------------------

type Writer struct {
	gz       *gzip.Writer
	buf      *bufio.Writer
	table    string
	cols     []Column
	rows     int64
	tables   int
	total    int64
	finished bool
}

func NewWriter(w io.Writer, h Header) (*Writer, error) {
	gz := gzip.NewWriter(w)
	wr := &Writer{gz: gz, buf: bufio.NewWriterSize(gz, 256*1024)}
	h.Format = FormatVersion
	if h.CreatedAt.IsZero() {
		h.CreatedAt = time.Now().UTC()
	}
	rec := map[string]any{"t": "header", "format": h.Format, "engine": h.Engine, "database": h.Database, "created_at": h.CreatedAt.UTC().Format(time.RFC3339)}
	if h.Anonymized {
		rec["anonymized"], rec["template"] = true, h.Template
	}
	if err := wr.record(rec); err != nil {
		return nil, err
	}
	return wr, nil
}

func (w *Writer) record(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if _, err := w.buf.Write(b); err != nil {
		return err
	}
	return w.buf.WriteByte('\n')
}

func (w *Writer) BeginTable(name string, cols []Column) error {
	return w.BeginTableDef(name, cols, nil)
}

// BeginTableDef is BeginTable with the table's definition (nil to omit it).
func (w *Writer) BeginTableDef(name string, cols []Column, def *Definition) error {
	if w.table != "" {
		return errors.New("BeginTable inside an open table")
	}
	w.table, w.cols, w.rows = name, cols, 0
	rec := map[string]any{"t": "table", "name": name, "columns": cols}
	if def != nil && def.Create != "" {
		rec["def"] = def
	}
	return w.record(rec)
}

// WriteRow takes raw driver values in column order.
func (w *Writer) WriteRow(values []any) error {
	if len(values) != len(w.cols) {
		return fmt.Errorf("row has %d values but table %s has %d columns", len(values), w.table, len(w.cols))
	}
	enc := make([]any, len(values))
	for i, v := range values {
		enc[i] = Encode(v, w.cols[i].Type)
	}
	w.rows++
	return w.record(map[string]any{"t": "row", "v": enc})
}

func (w *Writer) EndTable() (int64, error) {
	if w.table == "" {
		return 0, errors.New("EndTable without BeginTable")
	}
	n := w.rows
	err := w.record(map[string]any{"t": "end", "name": w.table, "rows": n})
	w.tables++
	w.total += n
	w.table, w.cols, w.rows = "", nil, 0
	return n, err
}

// Close writes the trailer. Skipping it (e.g. after an error) leaves a dump
// that readers reject as incomplete, which is the point.
func (w *Writer) Close() error {
	if w.finished {
		return nil
	}
	w.finished = true
	if w.table != "" {
		return errors.New("Close with an open table")
	}
	if err := w.record(map[string]any{"t": "trailer", "tables": w.tables, "rows": w.total}); err != nil {
		return err
	}
	if err := w.buf.Flush(); err != nil {
		return err
	}
	return w.gz.Close()
}

// ---- reader -----------------------------------------------------------------

type ItemKind int

const (
	ItemTable ItemKind = iota + 1
	ItemRow
	ItemEnd
	ItemTrailer
)

type Item struct {
	Kind    ItemKind
	Table   string
	Columns []Column    // ItemTable
	Def     *Definition // ItemTable, nil when the dump carries none
	Values  []any       // ItemRow, decoded
	Rows    int64       // ItemEnd: rows in the table; ItemTrailer: total rows
	Tables  int         // ItemTrailer
}

type Reader struct {
	br      *bufio.Reader
	header  Header
	cur     string
	curRows int64
	tables  int
	total   int64
	done    bool
}

func NewReader(r io.Reader) (*Reader, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("%w: not a gzip stream (%v)", ErrCorrupt, err)
	}
	rd := &Reader{br: bufio.NewReaderSize(gz, 256*1024)}
	rec, err := rd.readRecord()
	if err != nil {
		return nil, err
	}
	if rec["t"] != "header" {
		return nil, fmt.Errorf("%w: first record is not a header", ErrCorrupt)
	}
	f, _ := rec["format"].(json.Number)
	ver, _ := f.Int64()
	if ver != FormatVersion {
		return nil, fmt.Errorf("unsupported dump format version %v (this server reads %d)", rec["format"], FormatVersion)
	}
	rd.header.Format = int(ver)
	rd.header.Engine, _ = rec["engine"].(string)
	rd.header.Database, _ = rec["database"].(string)
	rd.header.Anonymized, _ = rec["anonymized"].(bool)
	rd.header.Template, _ = rec["template"].(string)
	if s, ok := rec["created_at"].(string); ok {
		rd.header.CreatedAt, _ = time.Parse(time.RFC3339, s)
	}
	return rd, nil
}

func (r *Reader) Header() Header { return r.header }

func (r *Reader) readRecord() (map[string]any, error) {
	line, err := r.br.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		if err == io.EOF {
			return nil, ErrIncomplete
		}
		return nil, fmt.Errorf("%w: %v", ErrCorrupt, err) // includes gzip checksum / unexpected EOF
	}
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.UseNumber()
	var rec map[string]any
	if err := dec.Decode(&rec); err != nil {
		return nil, fmt.Errorf("%w: bad record: %v", ErrCorrupt, err)
	}
	return rec, nil
}

// Next returns the next item, or io.EOF after the trailer has been read and checked.
func (r *Reader) Next() (Item, error) {
	if r.done {
		return Item{}, io.EOF
	}
	rec, err := r.readRecord()
	if err != nil {
		return Item{}, err
	}
	switch rec["t"] {
	case "table":
		if r.cur != "" {
			return Item{}, fmt.Errorf("%w: table %s started inside %s", ErrCorrupt, rec["name"], r.cur)
		}
		name, _ := rec["name"].(string)
		var cols []Column
		if raw, err := json.Marshal(rec["columns"]); err == nil {
			_ = json.Unmarshal(raw, &cols)
		}
		var def *Definition
		if raw, ok := rec["def"]; ok {
			if b, err := json.Marshal(raw); err == nil {
				var d Definition
				if json.Unmarshal(b, &d) == nil && d.Create != "" {
					def = &d
				}
			}
		}
		r.cur, r.curRows = name, 0
		return Item{Kind: ItemTable, Table: name, Columns: cols, Def: def}, nil
	case "row":
		if r.cur == "" {
			return Item{}, fmt.Errorf("%w: row outside a table", ErrCorrupt)
		}
		arr, _ := rec["v"].([]any)
		vals := make([]any, len(arr))
		for i, v := range arr {
			vals[i] = Decode(v)
		}
		r.curRows++
		return Item{Kind: ItemRow, Table: r.cur, Values: vals}, nil
	case "end":
		n, _ := rec["rows"].(json.Number)
		want, _ := n.Int64()
		if rec["name"] != r.cur || want != r.curRows {
			return Item{}, fmt.Errorf("%w: table %s declares %d rows but %d were read", ErrCorrupt, r.cur, want, r.curRows)
		}
		it := Item{Kind: ItemEnd, Table: r.cur, Rows: r.curRows}
		r.tables++
		r.total += r.curRows
		r.cur = ""
		return it, nil
	case "trailer":
		t, _ := rec["tables"].(json.Number)
		rw, _ := rec["rows"].(json.Number)
		wantT, _ := t.Int64()
		wantR, _ := rw.Int64()
		if r.cur != "" || int(wantT) != r.tables || wantR != r.total {
			return Item{}, fmt.Errorf("%w: trailer says %d tables / %d rows, read %d / %d", ErrCorrupt, wantT, wantR, r.tables, r.total)
		}
		// Drain to EOF so gzip verifies its own checksum and length; without this a
		// file cut inside gzip's footer would still look complete.
		if _, err := r.br.ReadByte(); err != io.EOF {
			if err == nil {
				return Item{}, fmt.Errorf("%w: data after the trailer", ErrCorrupt)
			}
			return Item{}, fmt.Errorf("%w: %v", ErrCorrupt, err)
		}
		r.done = true
		return Item{Kind: ItemTrailer, Tables: r.tables, Rows: r.total}, nil
	default:
		return Item{}, fmt.Errorf("%w: unknown record type %v", ErrCorrupt, rec["t"])
	}
}

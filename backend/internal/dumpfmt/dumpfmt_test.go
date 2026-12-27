// SPDX-License-Identifier: AGPL-3.0-only

package dumpfmt

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

func writeSample(t *testing.T, rows [][]any) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := NewWriter(&buf, Header{Engine: "sqlite", Database: "src"})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.BeginTable("t", []Column{{Name: "id", Type: "integer", PK: true}, {Name: "v", Type: "text"}, {Name: "b", Type: "blob"}}); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if err := w.WriteRow(r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.EndTable(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func readAll(b []byte) ([][]any, error) {
	r, err := NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	var rows [][]any
	for {
		it, err := r.Next()
		if err == io.EOF {
			return rows, nil
		}
		if err != nil {
			return rows, err
		}
		if it.Kind == ItemRow {
			rows = append(rows, it.Values)
		}
	}
}

func TestRoundTripTrickyValues(t *testing.T) {
	ts := time.Date(2026, 3, 4, 5, 6, 7, 123456789, time.UTC)
	in := [][]any{
		{int64(math.MaxInt64), "line1\nline2\t\"quoted\" é 日本", []byte{0, 1, 2, 255}},
		{int64(-9007199254740993), nil, nil}, // beyond float64's exact range
		{int64(1), ts.Format(time.RFC3339Nano), []byte("text-as-bytes")},
		{int64(2), "", []byte{}},
	}
	got, err := readAll(writeSample(t, in))
	if err != nil {
		t.Fatal(err)
	}
	want := [][]any{
		{int64(math.MaxInt64), "line1\nline2\t\"quoted\" é 日本", []byte{0, 1, 2, 255}},
		{int64(-9007199254740993), nil, nil},
		{int64(1), ts.Format(time.RFC3339Nano), []byte("text-as-bytes")},
		{int64(2), "", []byte{}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %#v\nwant %#v", got, want)
	}
}

func TestTextBytesFromDriversBecomeStrings(t *testing.T) {
	// MySQL returns TEXT columns as []byte: for a text column they must come back as a string.
	var buf bytes.Buffer
	w, _ := NewWriter(&buf, Header{})
	w.BeginTable("t", []Column{{Name: "name", Type: "varchar(20)"}})
	w.WriteRow([]any{[]byte("hello")})
	w.EndTable()
	w.Close()
	rows, err := readAll(buf.Bytes())
	if err != nil || rows[0][0] != "hello" {
		t.Fatalf("got %#v, %v", rows, err)
	}
}

func TestTimeFloatSpecials(t *testing.T) {
	ts := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("x", 3600))
	var buf bytes.Buffer
	w, _ := NewWriter(&buf, Header{})
	w.BeginTable("t", []Column{{Name: "a"}, {Name: "b"}, {Name: "c"}, {Name: "d"}})
	w.WriteRow([]any{ts, math.Inf(1), 3.14159, true})
	w.EndTable()
	w.Close()
	rows, err := readAll(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	gotT := rows[0][0].(time.Time)
	if !gotT.Equal(ts) {
		t.Fatalf("time changed instant: %v vs %v", gotT, ts)
	}
	if !math.IsInf(rows[0][1].(float64), 1) || rows[0][2] != 3.14159 || rows[0][3] != true {
		t.Fatalf("got %#v", rows[0])
	}
}

func TestTruncatedDumpIsRejected(t *testing.T) {
	var buf bytes.Buffer
	w, _ := NewWriter(&buf, Header{})
	w.BeginTable("t", []Column{{Name: "id"}})
	for i := 0; i < 1000; i++ {
		w.WriteRow([]any{int64(i)})
	}
	w.EndTable()
	// no Close(): the trailer is never written, like a crashed export
	w.buf.Flush()
	w.gz.Close()
	if _, err := readAll(buf.Bytes()); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("expected ErrIncomplete, got %v", err)
	}
}

func TestByteTruncationIsRejected(t *testing.T) {
	good := writeSample(t, [][]any{{int64(1), "a", []byte("x")}, {int64(2), "b", []byte("y")}})
	for _, cut := range []int{len(good) - 1, len(good) / 2, 20} {
		if _, err := readAll(good[:cut]); err == nil {
			t.Fatalf("cut at %d/%d was accepted", cut, len(good))
		}
	}
}

func TestRowCountMismatchIsRejected(t *testing.T) {
	var raw bytes.Buffer
	gz := gzip.NewWriter(&raw)
	gz.Write([]byte(`{"t":"header","format":1,"engine":"x","database":"d","created_at":"2026-01-01T00:00:00Z"}` + "\n" +
		`{"t":"table","name":"t","columns":[{"name":"id","type":"int"}]}` + "\n" +
		`{"t":"row","v":[1]}` + "\n" +
		`{"t":"end","name":"t","rows":2}` + "\n" +
		`{"t":"trailer","tables":1,"rows":2}` + "\n"))
	gz.Close()
	if _, err := readAll(raw.Bytes()); !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "declares 2 rows") {
		t.Fatalf("got %v", err)
	}
}

func TestUnsupportedVersionAndGarbage(t *testing.T) {
	if _, err := NewReader(strings.NewReader("not gzip")); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("garbage: %v", err)
	}
	var raw bytes.Buffer
	gz := gzip.NewWriter(&raw)
	gz.Write([]byte(`{"t":"header","format":99}` + "\n"))
	gz.Close()
	if _, err := NewReader(&raw); err == nil || !strings.Contains(err.Error(), "unsupported dump format") {
		t.Fatalf("version: %v", err)
	}
}

func TestLargeRowBeyondScannerLimit(t *testing.T) {
	big := strings.Repeat("a", 5<<20) // 5 MB in one value; bufio.Scanner's default 64KB token would fail
	got, err := readAll(writeSample(t, [][]any{{int64(1), big, []byte("b")}}))
	if err != nil || got[0][1] != big {
		t.Fatalf("err=%v len=%d", err, len(got))
	}
}

func TestDefinitionRoundTripsAndIsOptional(t *testing.T) {
	var buf bytes.Buffer
	w, err := NewWriter(&buf, Header{Engine: "postgres", Database: "src"})
	if err != nil {
		t.Fatal(err)
	}
	cols := []Column{{Name: "id", Type: "integer", PK: true}}
	def := &Definition{Create: "CREATE TABLE {{self}} (id integer PRIMARY KEY)", After: []string{"CREATE INDEX i ON {{self}} (id)"}}
	for name, d := range map[string]*Definition{"a": def, "b": nil} {
		if err := w.BeginTableDef(name, cols, d); err != nil {
			t.Fatal(err)
		}
		if _, err := w.EndTable(); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*Definition{}
	for {
		it, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if it.Kind == ItemTable {
			got[it.Table] = it.Def
		}
	}
	if !reflect.DeepEqual(got["a"], def) {
		t.Errorf("table a definition = %#v, want %#v", got["a"], def)
	}
	if got["b"] != nil {
		t.Errorf("table b should have no definition, got %#v", got["b"])
	}
}

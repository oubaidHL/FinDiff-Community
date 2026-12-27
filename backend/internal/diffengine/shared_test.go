// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/store"
)

func (f *scanFixture) column(mapping, column string, on bool) {
	f.t.Helper()
	if _, err := f.st.UpsertColumnMapping(f.ctx, store.ColumnMapping{TableMappingID: mapping, RawColumnName: column, IsMonitored: on}); err != nil {
		f.t.Fatal(err)
	}
}

// bytesTable has rows whose bytes all look the same once they are kept as text.
func bytesTable() []map[string]interface{} {
	rows := make([]map[string]interface{}, 6)
	for i := range rows {
		rows[i] = map[string]interface{}{"id": int64(i + 1), "guid": []byte{0xF0 + byte(i), 0x01}, "note": "n"}
	}
	return rows
}

// FinDiff keeps bytes that are no text only as signs that stand for "unreadable". When the columns
// differ from last time, the values must still be compared exactly.
func TestBytesAreComparedExactlyWhenTheColumnsChange(t *testing.T) {
	setNote := func(rows []map[string]interface{}, v interface{}) {
		for _, r := range rows {
			r["note"] = v
		}
	}
	for _, keyed := range []string{"key", "feed", "no key", "gains a key"} {
		for how, change := range map[string]func(*scanFixture, string, *memTable){
			"switched off": func(f *scanFixture, id string, m *memTable) { f.column(id, "note", false) },
			"dropped": func(_ *scanFixture, _ string, m *memTable) {
				for _, r := range m.rows {
					delete(r, "note")
				}
			},
			"added": func(_ *scanFixture, _ string, m *memTable) {
				for _, r := range m.rows {
					r["more"] = "m"
				}
			},
			"other bytes switched off": func(f *scanFixture, id string, m *memTable) {
				setNote(m.rows, []byte("\xff\xfe"))
				f.column(id, "note", false)
			},
			"other bytes dropped": func(_ *scanFixture, _ string, m *memTable) {
				for _, r := range m.rows {
					delete(r, "note")
				}
			},
		} {
			for _, changed := range []int{0, 2} {
				t.Run(fmt.Sprintf("%s, %s, %d changes", keyed, how, changed), func(t *testing.T) {
					f := newScanFixture(t)
					id := f.monitor("mem")
					m := &memTable{engine: "mssql", keyed: keyed == "key" || keyed == "feed", rows: bytesTable()}
					if keyed == "feed" {
						if err := f.st.UpdateTableScanSettings(f.ctx, id, "mssql_change_tracking", "", 100, nil, false); err != nil {
							t.Fatal(err)
						}
					}
					if strings.HasPrefix(how, "other bytes") {
						setNote(m.rows, []byte("\xff\xfe"))
					}
					f.scanMemOK(m)

					m.rows = bytesTable()
					change(f, id, m)
					for i := range changed {
						m.rows[i]["guid"] = []byte{0xE0 + byte(i), 0x01}
					}
					m.keyed = keyed != "no key"
					f.scanMemOK(m)
					f.scanMemOK(m)
					switch {
					case how == "other bytes dropped": // cannot be known: said, not guessed
						f.wantCounts(0, 0, 0)
						got := f.messages("VALUES_NOT_COMPARED")
						if len(got) != 1 || got[0].Severity != "WARN" {
							t.Fatalf("messages %+v, want one warning", got)
						}
					case keyed == "no key":
						f.wantCounts(changed, 0, changed)
					case keyed == "gains a key":
						// the rows of the copy are found by content, the changed ones by their key
						f.wantCounts(0, changed, 0)
					default:
						f.wantCounts(0, changed, 0)
					}
					if how != "other bytes dropped" && len(f.messages("VALUES_NOT_COMPARED")) > 0 {
						t.Fatal("a warning without a reason")
					}
				})
			}
		}
	}
}

// The feed reads a row with a column that the scan's look at the structure did not see yet.
func TestAFeedComparesBytesExactlyNextToANewColumn(t *testing.T) {
	f := newScanFixture(t)
	id := f.monitor("mem")
	if err := f.st.UpdateTableScanSettings(f.ctx, id, "mssql_change_tracking", "", 100, nil, false); err != nil {
		t.Fatal(err)
	}
	m := &memTable{engine: "mssql", keyed: true, rows: bytesTable()}
	f.scanMemOK(m)
	for i, b := range []byte{0xF0, 0xE1} { // row 1 is the same, row 2 changed
		r := map[string]interface{}{"id": int64(i + 1), "guid": []byte{b, 0x01}, "note": "n", "more": "m"}
		m.changes = append(m.changes, adapters.ChangedRow{PrimaryKey: r, Data: r})
	}
	f.scanMemOK(m)
	f.wantCounts(0, 1, 0)
}

// A key is known exactly, so bytes in it are no reason for doubt.
func TestBytesInTheKeyAreNoReasonForAWarning(t *testing.T) {
	f := newScanFixture(t)
	f.monitor("mem")
	rows := func() []map[string]interface{} {
		return []map[string]interface{}{{"id": []byte("\xf0\x01"), "other": []byte("\xf1"), "v": "1"}, {"id": []byte("\xf0\x02"), "other": []byte("\xf2"), "v": "1"}}
	}
	m := &memTable{engine: "mssql", keyed: true, rows: rows()}
	f.scanMemOK(m)
	m.rows = rows()
	delete(m.rows[0], "other")
	delete(m.rows[1], "other")
	m.rows[1]["v"] = "2"
	f.scanMemOK(m)
	f.wantCounts(0, 1, 0)
	if len(f.messages("VALUES_NOT_COMPARED")) > 0 {
		t.Fatal("a warning without a reason")
	}
}

func TestRoundedFloatsNextToBytesAreComparedExactly(t *testing.T) {
	for _, keyed := range []bool{true, false} {
		f := newScanFixture(t)
		f.monitor("mem")
		m := &memTable{engine: "mysql", keyed: keyed}
		m.rows = []map[string]interface{}{roundedBy111(floatRow(1, 1234567, "\xff\x01")), roundedBy111(floatRow(2, 7654321, "\xff\x02")), roundedBy111(floatRow(3, 7654321, "\xff\x03"))}
		f.scanMemOK(m)
		f.madeBy111()
		m.rows = []map[string]interface{}{floatRow(1, 1234567, "\xff\x01"), floatRow(2, 7654321, "\xfe\x02"), floatRow(3, 7654321, "\xff\x03")}
		for _, r := range m.rows {
			r["note"] = "n"
		}
		f.scanMemOK(m)
		if keyed {
			f.wantCounts(0, 1, 0)
		} else {
			f.wantCounts(1, 0, 1)
		}
	}
}

// Random changes of bytes that all look the same as text, while columns come and go.
func TestRandomBytesAreReportedExactly(t *testing.T) {
	for _, keyed := range []bool{true, false} {
		r := randomSeed(t, 7)
		f := newScanFixture(t)
		id := f.monitor("mem")
		m := &memTable{engine: "mssql", keyed: keyed}
		columns, off, added := []string{"guid", "file", "note"}, map[string]bool{}, 0
		value := func(c string) interface{} {
			if c == "guid" || c == "file" {
				return []byte{0xF0 + byte(r.Intn(4)), 0x01}
			}
			return fmt.Sprint(r.Intn(2))
		}
		for i := range 12 {
			row := map[string]interface{}{"id": int64(i + 1)}
			if !keyed {
				row["id"] = int64(i % 3) // no key: rows may be equal
			}
			for _, c := range columns {
				row[c] = value(c)
			}
			m.rows = append(m.rows, row)
		}
		watched := func() []string {
			return slices.DeleteFunc(append([]string{"id"}, columns...), func(c string) bool { return off[c] })
		}
		var before []map[string]interface{}
		var had []string
		remember := func() {
			before, had = nil, watched()
			for _, row := range m.rows {
				before = append(before, maps.Clone(row))
			}
		}
		f.scanMemOK(m)
		remember()
		total := 0
		for round := range randomRounds(300) {
			for range r.Intn(4) {
				c := columns[r.Intn(len(columns))]
				m.rows[r.Intn(len(m.rows))][c] = value(c)
			}
			switch r.Intn(4) {
			case 0: // one column with bytes and all others can be switched
				if c := columns[1+r.Intn(len(columns)-1)]; c != "file" {
					off[c] = !off[c]
					f.column(id, c, !off[c])
				}
			case 1:
				if len(columns) == 8 {
					break
				}
				added++
				c := fmt.Sprintf("c%d", added)
				columns = append(columns, c)
				for _, row := range m.rows {
					row[c] = "0"
				}
			}
			shared := slices.DeleteFunc(watched(), func(c string) bool { return !slices.Contains(had, c) })
			key := func(row map[string]interface{}) string {
				out := ""
				for _, c := range shared {
					out += common.Normalize(row[c]) + "|"
				}
				return out
			}
			want := 0
			if keyed {
				for i := range m.rows {
					if key(m.rows[i]) != key(before[i]) {
						want++
					}
				}
			} else {
				left := map[string]int{}
				for i := range m.rows {
					left[key(before[i])]++
					left[key(m.rows[i])]--
				}
				for _, n := range left {
					want += max(n, 0) * 2
				}
			}
			f.scanMemOK(m)
			got := 0
			for _, n := range f.counts() {
				got += n
			}
			if got -= total; got != want {
				t.Fatalf("key %v, round %d: %d events, want %d", keyed, round, got, want)
			}
			total += got
			remember()
		}
		if len(f.messages("VALUES_NOT_COMPARED")) > 0 {
			t.Fatal("nothing was uncertain here")
		}
		t.Logf("key %v: %d events", keyed, total)
	}
}

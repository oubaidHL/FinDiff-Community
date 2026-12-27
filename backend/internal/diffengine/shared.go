// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

// When a table's columns are others than last time (one was added, dropped, or switched on or off),
// a stored row and the row read now are compared on the columns both have. The stored values alone
// are not enough for that: they are kept as text, and every byte that is no text (in a GUID or a
// BLOB) became the same sign, so two different values can look equal. The stored hash is exact,
// though: put together the row as it was, and its hash must be the stored one.

type sameness int

const (
	different sameness = iota
	same
	unsure // they look the same, but bytes that are gone now make it impossible to be certain
)

// unreadable is what a byte that is no text became in the stored values.
const unreadable = string(utf8.RuneError)

// storedText is a value the way the store gives it back.
func storedText(v interface{}) string {
	s := common.Normalize(v)
	if utf8.ValidString(s) {
		return s
	}
	return string([]rune(s))
}

// storedRow is a row as it was stored.
type storedRow struct {
	hash   string
	values map[string]string
}

func parseStored(hash, dataJSON string) (storedRow, error) {
	s := storedRow{hash: hash}
	return s, json.Unmarshal([]byte(dataJSON), &s.values)
}

// compare tells whether the stored row has the same values as row in the columns both have. Rows
// with the same columns and another hash are different. whole is the same row with the columns that
// are switched off in Schema Manager, and key are columns already known to be equal.
func (s storedRow) compare(row, whole map[string]interface{}, key []string) sameness {
	was := make(map[string]interface{}, len(s.values))
	missing, doubt, lost := false, false, false
	for c, old := range s.values {
		if now, ok := row[c]; ok {
			if storedText(now) != old {
				return different
			}
			was[c] = now
			doubt = doubt || strings.Contains(old, unreadable) && !slices.Contains(key, c)
			continue
		}
		missing = true
		was[c] = old
		if strings.Contains(old, unreadable) {
			// A column that is only switched off can still be read. If the hash is another one all the
			// same, some bytes of the row did change, and that is reported.
			if now, ok := whole[c]; ok && storedText(now) == old {
				was[c] = now
			} else {
				lost = true
			}
		}
	}
	switch {
	case !missing && len(row) == len(s.values):
		return different
	case !doubt || common.RowHash(was) == s.hash:
		return same
	case lost:
		return unsure
	}
	return different
}

// tally counts rows whose stored hash changed only because columns were added, dropped, or switched
// on or off: no change is reported for them.
type tally struct {
	Rebaselined int // no value they share changed
	Unsure      int // the same, except that some bytes could not be compared
}

func (t *tally) count(s sameness) {
	if s == unsure {
		t.Unsure++
	} else {
		t.Rebaselined++
	}
}

func (t *tally) add(o tally) {
	t.Rebaselined += o.Rebaselined
	t.Unsure += o.Unsure
}

// sharedIndex finds rows of a table by the columns they share with a stored row.
type sharedIndex struct {
	rows   liveIndex
	byText map[string][]sharedRow
}

// sharedRow stands for all rows of the table with the same exact values.
type sharedRow struct {
	id         string // in rows
	row, whole map[string]interface{}
}

// indexShared prepares the rows that are not matched yet for stored rows with the given columns. form
// gives the row to compare with, or nil to leave it out.
func indexShared(live []*liveRow, columns []string, form func(map[string]interface{}) (map[string]interface{}, error)) (*sharedIndex, error) {
	idx := &sharedIndex{rows: liveIndex{}, byText: map[string][]sharedRow{}}
	for _, l := range live {
		if l.matched {
			continue
		}
		row, err := form(l.row)
		if err != nil {
			return nil, err
		}
		if row == nil {
			continue
		}
		exact, text := map[string]interface{}{}, map[string]interface{}{}
		for _, c := range columns {
			if v, ok := row[c]; ok {
				exact[c], text[c] = v, storedText(v)
			} else if v, ok := l.whole[c]; ok && strings.Contains(storedText(v), unreadable) {
				exact[c] = v
			}
		}
		id := common.RowHash(exact)
		if len(idx.rows[id]) == 0 {
			t := common.RowHash(text)
			idx.byText[t] = append(idx.byText[t], sharedRow{id: id, row: row, whole: l.whole})
		}
		idx.rows[id] = append(idx.rows[id], l)
	}
	return idx, nil
}

// take finds a row that is the stored one, a certain match before an uncertain one.
func (idx *sharedIndex) take(s storedRow, shared []string) (*liveRow, sameness) {
	text := make(map[string]interface{}, len(shared))
	for _, c := range shared {
		text[c] = s.values[c]
	}
	candidates := idx.byText[common.RowHash(text)]
	for _, want := range []sameness{same, unsure} {
		again := false
		for _, r := range candidates {
			if !idx.rows.has(r.id) {
				continue
			}
			got := s.compare(r.row, r.whole, nil)
			if got == want {
				return idx.rows.take(r.id), got
			}
			again = again || got == unsure
		}
		if !again {
			break
		}
	}
	return nil, different
}

func (svc *Service) reportUnsure(ctx context.Context, databaseID, table string, rows int) {
	if rows == 0 {
		return
	}
	svc.telemetry.Emit(ctx, "VALUES_NOT_COMPARED", "diffengine", telemetry.Warn, &databaseID,
		fmt.Sprintf("%s: a column with bytes (for example a GUID or a file) was dropped or switched off. In %d row(s) FinDiff can no longer tell whether other bytes changed since the scan before, so if they did, that is not in the history. All other values were compared, and from now on every change is reported again.", table, rows),
		map[string]interface{}{"table": table, "rows": rows})
}

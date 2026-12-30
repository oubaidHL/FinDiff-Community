// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/networkini/findiff/backend/internal/readonly"
)

// StatsObjectLimit is how many tables, and how many parts of tables, are read at most, next to the
// watched ones. StatsRunLimit is the same for the runs. Only tests change them.
var (
	StatsObjectLimit = 10_000
	StatsRunLimit    = 2_000
)

// namesAtOnce keeps a query below the number of values that every engine takes.
const namesAtOnce = 500

// Listed reads the first limit rows. When there are more, it also reads the rows of the named tables,
// wherever they stand. read adds one row to the limit, and only asks for names when it gets some.
func Listed(limit int, names []string, read func(names []string) ([]map[string]interface{}, error), key func(map[string]interface{}) string) (rows []map[string]interface{}, cut bool, err error) {
	rows, err = read(nil)
	if err != nil || len(rows) <= limit {
		return rows, false, err
	}
	var out []map[string]interface{}
	seen := map[string]bool{}
	for chunk := range slices.Chunk(names, namesAtOnce) {
		named, err := read(chunk)
		if err != nil {
			return nil, true, err
		}
		for _, row := range named {
			seen[key(row)] = true
		}
		out = append(out, named...)
	}
	for _, row := range rows[:limit] {
		if !seen[key(row)] {
			out = append(out, row)
		}
	}
	return out, true, nil
}

// InNames is a condition that a column is one of the names, whose first value is number first.
func InNames(column string, names []string, first int, placeholder func(int) string) (string, []any) {
	marks, args := make([]string, len(names)), make([]any, len(names))
	for i, n := range names {
		marks[i], args[i] = placeholder(first+i), n
	}
	return column + " IN (" + strings.Join(marks, ", ") + ")", args
}

// SelectMaps runs a query on the catalogue of a monitored database, after the read-only guard.
func SelectMaps(ctx context.Context, db Queryer, query string, args ...any) ([]map[string]interface{}, error) {
	if err := readonly.Check(query); err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return ScanRows(rows)
}

// Text is a catalogue value as text, "" for NULL.
func Text(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return ""
	case []byte:
		return string(x)
	case string:
		return x
	}
	return fmt.Sprint(v)
}

// Whole is a catalogue number, nil for NULL. The drivers hand numbers over as different types.
func Whole(v interface{}) *int64 {
	var n int64
	switch x := v.(type) {
	case nil:
		return nil
	case int64:
		n = x
	case int32:
		n = int64(x)
	case float32:
		n = int64(x)
	case float64:
		n = int64(x)
	default:
		text := strings.TrimSpace(Text(v))
		f, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return nil
		}
		if i, err := strconv.ParseInt(text, 10, 64); err == nil {
			return &i
		}
		n = int64(f)
	}
	return &n
}

// Yes reads a catalogue flag, whatever the driver makes of it.
func Yes(v interface{}) bool {
	switch x := v.(type) {
	case bool:
		return x
	}
	switch strings.ToLower(Text(v)) {
	case "1", "t", "true", "yes", "y", "on":
		return true
	}
	return false
}

// AgeToTime turns "so many seconds ago", as counted by the clock of the database, into a time.
// The databases keep these dates without a time zone, so an age is the only safe thing to read.
func AgeToTime(now time.Time, seconds interface{}) *time.Time {
	s := Whole(seconds)
	if s == nil {
		return nil
	}
	t := now.Add(-time.Duration(*s) * time.Second).UTC().Truncate(time.Second)
	return &t
}

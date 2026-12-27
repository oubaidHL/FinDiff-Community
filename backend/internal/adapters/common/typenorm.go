// SPDX-License-Identifier: AGPL-3.0-only

// Package common holds logic shared by every engine adapter: generic row
// scanning, cross-engine value normalization, and row/table hashing. Keeping
// this in one place is deliberate — the biggest correctness risk in FinDiff
// is two engines hashing the same logical value differently (e.g. Oracle
// NUMBER vs Postgres NUMERIC vs MySQL DECIMAL for "4.50"), which would make
// snapshots and drift comparisons wrong. Normalize here, once.
package common

import (
	"database/sql/driver"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// nullSentinel is deliberately not a plausible real value, so a column that
// is actually the string "NULL" doesn't collide with a true SQL NULL.
const nullSentinel = "\x00NULL\x00"

// ShowNull replaces the internal mark for an empty (NULL) value with the word people know. For
// texts that leave FinDiff only: never for values that are stored or compared.
func ShowNull(s string) string { return strings.ReplaceAll(s, nullSentinel, "NULL") }

// ShowNullJSON does the same in a stored JSON object of values, where it becomes a JSON null.
func ShowNullJSON(s string) string {
	return strings.ReplaceAll(s, `"\u0000NULL\u0000"`, "null")
}

// CSVSafe neutralises spreadsheet formula injection: Excel/Sheets execute a cell that starts with
// = + - @ (or tab/CR). Row values and comments are untrusted; a quote in front makes them inert text.
func CSVSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// TextTime is a time that its database stores as plain text (SQLite). It is normalised like any
// other time, but where the value goes back into a query or into a copy, the text is what counts.
type TextTime struct {
	time.Time
	Text string
}

func (t TextTime) Value() (driver.Value, error) { return t.Text, nil }
func (t TextTime) String() string               { return t.Text }

// CursorText renders a value for a stored scan position that is later compared with the column. A
// time keeps its own zone, not UTC: for a column without a zone the time on the clock is the value.
func CursorText(v interface{}) string {
	switch t := v.(type) {
	case TextTime:
		return t.Text
	case time.Time:
		return t.Format(time.RFC3339Nano)
	}
	return Normalize(v)
}

// Normalize renders a driver-returned value as a canonical string so the same
// logical value hashes identically regardless of source engine/driver type.
func Normalize(v interface{}) string {
	switch val := v.(type) {
	case nil:
		return nullSentinel
	case []byte:
		return string(val)
	case string:
		return val
	case time.Time:
		return val.UTC().Format(time.RFC3339Nano)
	case TextTime:
		return Normalize(val.Time)
	case bool:
		if val {
			return "true"
		}
		return "false"
	case float32:
		return normalizeFloat(float64(val))
	case float64:
		return normalizeFloat(val)
	default:
		return fmt.Sprintf("%v", val)
	}
}

// NormalizeRow renders every value in a row through Normalize, producing a
// map suitable for JSON serialization (old_values_json/new_values_json,
// snapshot_rows.row_data_json) that is both human-readable and consistent
// with what RowHash actually hashed.
func NormalizeRow(row map[string]interface{}) map[string]string {
	out := make(map[string]string, len(row))
	for k, v := range row {
		out[k] = Normalize(v)
	}
	return out
}

// normalizeFloat trims trailing zeros so 4.50 and 4.5 normalize identically
// across engines that represent decimals with different native precision.
func normalizeFloat(f float64) string {
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(s, "0")
		s = strings.TrimRight(s, ".")
	}
	return s
}

// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

// DriftTableSummary counts one table's differences. Directions follow the Drift
// View: an INSERT row exists only in B (so it is "missing in A"), a DELETE only
// in A ("missing in B"), an UPDATE exists in both with different values.
type DriftTableSummary struct {
	Table      string `json:"table"`
	MissingInA int    `json:"missing_in_a"`
	MissingInB int    `json:"missing_in_b"`
	Differs    int    `json:"differs"`
	Error      string `json:"error,omitempty"`
}

type DriftSummary struct {
	Total  int                 `json:"total"`
	Tables []DriftTableSummary `json:"tables"`
}

func hash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:8])
}

// SummarizeDrift reduces a comparison to per-table counts and a signature.
// The signature identifies *which* differences exist (table, row, direction and
// the values on both sides), independent of ordering, so a scheduled check can
// alert when drift appears or changes but stay quiet while the same drift
// simply persists.
func SummarizeDrift(drifts []TableDrift) (DriftSummary, string) {
	sum := DriftSummary{Tables: []DriftTableSummary{}}
	var lines []string

	for _, d := range drifts {
		ts := DriftTableSummary{Table: d.TableName, Error: d.Error}
		for _, r := range d.Rows {
			switch r.ChangeType {
			case "INSERT":
				ts.MissingInA++
			case "DELETE":
				ts.MissingInB++
			default:
				ts.Differs++
			}
			lines = append(lines, fmt.Sprintf("%s|%s|%s|%s|%s", d.TableName, r.RowKey, r.ChangeType, hash(r.OldValuesJSON), hash(r.NewValuesJSON)))
		}
		if ts.Error != "" {
			lines = append(lines, fmt.Sprintf("%s|ERROR|%s", d.TableName, ts.Error))
		}
		sum.Total += ts.MissingInA + ts.MissingInB + ts.Differs
		if ts.MissingInA+ts.MissingInB+ts.Differs > 0 || ts.Error != "" {
			sum.Tables = append(sum.Tables, ts)
		}
	}
	sort.Slice(sum.Tables, func(i, j int) bool { return sum.Tables[i].Table < sum.Tables[j].Table })
	sort.Strings(lines)
	if len(lines) == 0 {
		return sum, ""
	}
	return sum, hash(strings.Join(lines, "\n"))
}

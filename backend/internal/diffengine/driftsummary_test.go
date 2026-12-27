// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import "testing"

func rd(key, typ, old, nw string) RowDiff {
	return RowDiff{RowKey: key, ChangeType: typ, OldValuesJSON: old, NewValuesJSON: nw}
}

func TestSummarizeDriftNoDrift(t *testing.T) {
	sum, sig := SummarizeDrift([]TableDrift{{TableName: "A", Rows: []RowDiff{}}, {TableName: "B"}})
	if sum.Total != 0 || sig != "" || len(sum.Tables) != 0 {
		t.Fatalf("identical databases must give an empty summary and signature: %+v %q", sum, sig)
	}
}

func TestSummarizeDriftCountsDirections(t *testing.T) {
	sum, sig := SummarizeDrift([]TableDrift{
		{TableName: "T", Rows: []RowDiff{rd("1", "INSERT", "", `{"v":"1"}`), rd("2", "INSERT", "", `{"v":"2"}`), rd("3", "DELETE", `{"v":"3"}`, ""), rd("4", "UPDATE", `{"v":"a"}`, `{"v":"b"}`)}},
		{TableName: "CLEAN"},
	})
	if sum.Total != 4 || len(sum.Tables) != 1 {
		t.Fatalf("summary = %+v", sum)
	}
	got := sum.Tables[0]
	if got.MissingInA != 2 || got.MissingInB != 1 || got.Differs != 1 {
		t.Fatalf("direction counts wrong: %+v (INSERT=missing in A, DELETE=missing in B)", got)
	}
	if sig == "" {
		t.Fatal("drift must produce a signature")
	}
}

func TestSignatureIsOrderIndependentButValueSensitive(t *testing.T) {
	a := []TableDrift{{TableName: "T", Rows: []RowDiff{rd("1", "UPDATE", `{"v":"a"}`, `{"v":"b"}`), rd("2", "DELETE", `{"v":"x"}`, "")}}, {TableName: "U", Rows: []RowDiff{rd("9", "INSERT", "", `{"v":"z"}`)}}}
	b := []TableDrift{{TableName: "U", Rows: []RowDiff{rd("9", "INSERT", "", `{"v":"z"}`)}}, {TableName: "T", Rows: []RowDiff{rd("2", "DELETE", `{"v":"x"}`, ""), rd("1", "UPDATE", `{"v":"a"}`, `{"v":"b"}`)}}}
	_, s1 := SummarizeDrift(a)
	_, s2 := SummarizeDrift(b)
	if s1 != s2 {
		t.Fatal("the same drift in a different order must have the same signature")
	}

	// the conflicting value changing (same row, same direction) is a *different* drift
	c := []TableDrift{{TableName: "T", Rows: []RowDiff{rd("1", "UPDATE", `{"v":"a"}`, `{"v":"CHANGED"}`), rd("2", "DELETE", `{"v":"x"}`, "")}}, a[1]}
	_, s3 := SummarizeDrift(c)
	if s3 == s1 {
		t.Fatal("a changed conflicting value must change the signature so it re-alerts")
	}

	// one more row of drift changes it too
	d := append([]TableDrift{}, a...)
	d[1] = TableDrift{TableName: "U", Rows: []RowDiff{rd("9", "INSERT", "", `{"v":"z"}`), rd("10", "INSERT", "", `{"v":"q"}`)}}
	if _, s4 := SummarizeDrift(d); s4 == s1 {
		t.Fatal("additional drift must change the signature")
	}
}

func TestSummarizeDriftReportsTableErrors(t *testing.T) {
	sum, sig := SummarizeDrift([]TableDrift{{TableName: "T", Error: "boom"}})
	if len(sum.Tables) != 1 || sum.Tables[0].Error != "boom" || sig == "" {
		t.Fatalf("a table-level error must be surfaced: %+v %q", sum, sig)
	}
}

// SPDX-License-Identifier: AGPL-3.0-only

package importexport

import (
	"bytes"
	"testing"
)

func sampleRows() []Row {
	return []Row{
		{TableName: "TBL_PARAM_RATES", BusinessLabel: "Auto-Lease Rates", CategoryPosition: "Interest Rates", Description: "Tier caps", IsMonitored: true},
		{TableName: "TBL_PARAM_RATES", ColumnName: "VAL_TIER_1", BusinessLabel: "Tier 1 Rate (%)", IsMonitored: true},
		{TableName: "TBL_PARAM_RATES", ColumnName: "MOD_DATE", BusinessLabel: "Last Modified", IsMonitored: false},
	}
}

func TestXLSXRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteXLSX(&buf, sampleRows()); err != nil {
		t.Fatal(err)
	}

	got, err := ReadXLSX(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}

	want := sampleRows()
	if len(got) != len(want) {
		t.Fatalf("expected %d rows, got %d: %+v", len(want), len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestCSVRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteCSV(&buf, sampleRows()); err != nil {
		t.Fatal(err)
	}

	got, err := ReadCSV(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}

	want := sampleRows()
	if len(got) != len(want) {
		t.Fatalf("expected %d rows, got %d: %+v", len(want), len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestIsBlankRowSkipped(t *testing.T) {
	// A truly blank spreadsheet row (every cell empty, including
	// is_monitored) — as opposed to a Row{} zero value, which still
	// serializes is_monitored as the literal text "false" and so isn't blank.
	raw := "schema_name,table_name,column_name,business_label,category_position,description,is_monitored\n" +
		"TBL_X,,,,,,\n" +
		",,,,,,\n"

	got, err := ReadCSV(bytes.NewReader([]byte(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("expected the fully-blank row to be skipped, got %d rows: %+v", len(got), got)
	}
}

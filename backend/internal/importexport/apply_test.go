// SPDX-License-Identifier: AGPL-3.0-only

package importexport

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/store"
)

func importInto(t *testing.T, before store.TableMapping, file string) (store.TableMapping, ApplyResult) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "findiff.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	dbID, err := st.CreateMonitoredDatabase(ctx, store.MonitoredDatabase{Name: "PROD", EngineType: "sqlite", ConnectionStringEncrypted: "x", SnapshotIntervalSeconds: 900, IsActive: true})
	if err != nil {
		t.Fatal(err)
	}
	group, err := st.CreateTableGroup(ctx, store.TableGroup{DatabaseID: dbID, Name: "Pricing"})
	if err != nil {
		t.Fatal(err)
	}
	before.DatabaseID, before.RawTableName, before.GroupID = dbID, "RATES", &group
	if _, err := st.UpsertTableMapping(ctx, before); err != nil {
		t.Fatal(err)
	}
	rows, err := ReadCSV(strings.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	live := []adapters.TableMetadata{{TableName: "RATES", Columns: []adapters.ColumnMetadata{{ColumnName: "ID"}, {ColumnName: "RATE"}}}}
	res, err := ApplyRows(ctx, st, dbID, live, rows)
	if err != nil {
		t.Fatal(err)
	}
	all, err := st.ListTableMappings(ctx, dbID)
	if err != nil || len(all) != 1 {
		t.Fatalf("mappings %+v %v", all, err)
	}
	if all[0].GroupID == nil || *all[0].GroupID != group {
		t.Error("the import took the table out of its group")
	}
	return all[0], res
}

const head = "schema_name,table_name,column_name,business_label,category_position,description,is_monitored\n"

func TestImportKeepsWhatTheFileDoesNotSay(t *testing.T) {
	before := store.TableMapping{BusinessLabel: "Lease rates", CategoryPosition: "Interest", Description: "Caps", IsMonitored: false}

	// only a line for a column: the table itself is not touched
	got, _ := importInto(t, before, head+",RATES,RATE,Rate in %,,,true\n")
	if got.BusinessLabel != "Lease rates" || got.CategoryPosition != "Interest" || got.Description != "Caps" || got.IsMonitored {
		t.Errorf("a column line changed the table: %+v", got)
	}
	// a line for the table is applied
	got, _ = importInto(t, before, head+",RATES,,New name,Interest,Caps,true\n")
	if got.BusinessLabel != "New name" || !got.IsMonitored {
		t.Errorf("the table line was not applied: %+v", got)
	}
}

func TestImportDoesNotGuessWhetherATableIsMonitored(t *testing.T) {
	before := store.TableMapping{BusinessLabel: "Lease rates", IsMonitored: true}
	got, res := importInto(t, before, head+",RATES,,Lease rates,,,maybe\n")
	if !got.IsMonitored || len(res.Errors) != 1 || !strings.Contains(res.Errors[0], "maybe") {
		t.Errorf("mapping %+v, errors %q", got, res.Errors)
	}
}

func TestReadCSVFromExcel(t *testing.T) {
	semi := "schema_name;table_name;column_name;business_label;category_position;description;is_monitored\r\n"
	for name, file := range map[string]string{
		"French Excel, UTF-8":        utf8BOM + semi + ";TAUX;;Taux d'intérêt, été;;;VRAI\r\n;TAUX;ID;;;;FAUX\r\n",
		"French Excel, Windows-1252": semi + ";TAUX;;Taux d'int\xe9r\xeat, \xe9t\xe9;;;VRAI\r\n;TAUX;ID;;;;FAUX\r\n",
		"English Excel":              utf8BOM + head + `,TAUX,,"Taux d'intérêt, été",,,TRUE` + "\r\n,TAUX,ID,,,,FALSE\r\n",
	} {
		rows, err := ReadCSV(strings.NewReader(file))
		if err != nil || len(rows) != 2 {
			t.Errorf("%s: %+v %v", name, rows, err)
			continue
		}
		if rows[0].TableName != "TAUX" || rows[0].BusinessLabel != "Taux d'intérêt, été" || !rows[0].IsMonitored || rows[1].IsMonitored {
			t.Errorf("%s: %+v", name, rows)
		}
	}
}

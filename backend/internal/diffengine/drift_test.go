// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/networkini/findiff/backend/internal/store"
)

func (f *scanFixture) monitorIn(db, table string) {
	f.t.Helper()
	if _, err := f.st.UpsertTableMapping(f.ctx, store.TableMapping{DatabaseID: db, RawTableName: table, IsMonitored: true}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *scanFixture) watch(other string) *store.DriftWatch {
	f.t.Helper()
	id, err := f.st.CreateDriftWatch(f.ctx, store.DriftWatch{Name: "w", DatabaseAID: f.db, DatabaseBID: other, IntervalMinutes: 60, Enabled: true})
	if err != nil {
		f.t.Fatal(err)
	}
	w, err := f.svc.RunDriftWatchNow(f.ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return w
}

func mustExec(t *testing.T, db *sql.DB, q string) {
	t.Helper()
	if _, err := db.Exec(q); err != nil {
		t.Fatal(err)
	}
}

func TestDriftOfATableThatCannotBeReadIsNotAMatch(t *testing.T) {
	f := newScanFixture(t)
	other, otherDB := f.addDatabase("prod")
	for _, table := range []string{"limits", "rates"} {
		f.monitorIn(f.db, table)
		f.monitorIn(other, table)
		f.exec(`CREATE TABLE ` + table + ` (id INTEGER PRIMARY KEY, v TEXT)`)
	}
	mustExec(t, otherDB, `CREATE TABLE limits (id INTEGER PRIMARY KEY, v TEXT)`) // rates is missing here

	drifts, err := f.svc.CompareDatabases(f.ctx, f.db, other)
	if err != nil {
		t.Fatal(err)
	}
	if len(drifts) != 2 || drifts[0].TableName != "limits" || drifts[0].Error != "" || !strings.Contains(drifts[1].Error, "rates") {
		t.Fatalf("got %+v", drifts)
	}
	if w := f.watch(other); w.LastStatus != DriftStatusError || !strings.Contains(w.LastError, "rates") {
		t.Fatalf("status %s (%s), want ERROR naming the table", w.LastStatus, w.LastError)
	}
}

func TestDriftWithNothingToCompareIsNotAMatch(t *testing.T) {
	f := newScanFixture(t)
	other, otherDB := f.addDatabase("prod")
	f.monitorIn(f.db, "a")
	f.monitorIn(other, "b")
	for _, table := range []string{"a", "b"} {
		f.exec(`CREATE TABLE ` + table + ` (id INTEGER)`)
		mustExec(t, otherDB, `CREATE TABLE `+table+` (id INTEGER)`)
	}
	drifts, err := f.svc.CompareDatabases(f.ctx, f.db, other)
	if err != nil || len(drifts) != 2 || drifts[0].OnlyMonitoredIn != "A" || drifts[1].OnlyMonitoredIn != "B" {
		t.Fatalf("got %+v, %v", drifts, err)
	}
	if w := f.watch(other); w.LastStatus != DriftStatusError {
		t.Fatalf("status %s, want ERROR", w.LastStatus)
	}
}

func TestDriftOfATableThatExistsOnOneSideOnly(t *testing.T) {
	f := newScanFixture(t)
	other, otherDB := f.addDatabase("prod")
	f.monitorIn(f.db, "limits")
	f.monitorIn(f.db, "same")
	f.monitorIn(other, "same")
	f.exec(`CREATE TABLE limits (id INTEGER)`)
	f.exec(`CREATE TABLE same (id INTEGER)`)
	mustExec(t, otherDB, `CREATE TABLE same (id INTEGER)`)
	if w := f.watch(other); w.LastStatus != DriftStatusError || !strings.Contains(w.LastError, "limits") {
		t.Fatalf("status %s (%s), want ERROR naming the table", w.LastStatus, w.LastError)
	}
}

func TestDriftCountsRepeatedRows(t *testing.T) {
	f := newScanFixture(t)
	other, otherDB := f.addDatabase("prod")
	f.monitorIn(f.db, "fees")
	f.monitorIn(other, "fees")
	for db, q := range map[*sql.DB]string{f.src: `INSERT INTO fees VALUES ('1.50'), ('1.50')`, otherDB: `INSERT INTO fees VALUES ('1.50')`} {
		mustExec(t, db, `CREATE TABLE fees (amount TEXT)`)
		mustExec(t, db, q)
	}
	if w := f.watch(other); w.LastStatus != DriftStatusDrift || w.LastDiffCount != 1 {
		t.Fatalf("status %s with %d differences, want DRIFT with 1", w.LastStatus, w.LastDiffCount)
	}
}

func TestPairTables(t *testing.T) {
	set := func(names ...string) map[string]liveTable {
		m := map[string]liveTable{}
		for _, n := range names {
			m[n] = liveTable{}
		}
		return m
	}
	for name, c := range map[string]struct {
		a, b map[string]liveTable
		want string
	}{
		"same names":              {set("public.b", "public.a"), set("public.a", "public.b"), "public.a=public.a public.b=public.b"},
		"mysql database names":    {set("staging.rates", "staging.x"), set("prod.rates"), "staging.rates=prod.rates staging.x="},
		"several schemas":         {set("public.users", "audit.log"), set("auth.users", "audit.log"), "audit.log=audit.log =auth.users public.users="},
		"sqlite names with a dot": {set("a.rates"), set("rates"), "a.rates= =rates"},
	} {
		var got []string
		for _, p := range pairTables(c.a, c.b) {
			got = append(got, p[0]+"="+p[1])
		}
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("%s: got %q, want %q", name, s, c.want)
		}
	}
}

func TestDriftWithAKeyOnOneSideOnly(t *testing.T) {
	const values = ` VALUES (1, 'a', '1.50'), (2, 'b', '2.50'), (3, 'c', '3.50')`
	for name, c := range map[string]struct {
		a, b string
		want int
	}{
		"key in A":          {`(id INTEGER PRIMARY KEY, name TEXT, fee TEXT)`, `(id INTEGER, name TEXT, fee TEXT)`, 1},
		"key in B":          {`(id INTEGER, name TEXT, fee TEXT)`, `(id INTEGER PRIMARY KEY, name TEXT, fee TEXT)`, 1},
		"different keys":    {`(id INTEGER PRIMARY KEY, name TEXT, fee TEXT)`, `(id INTEGER, name TEXT PRIMARY KEY, fee TEXT)`, 1},
		"key not in B":      {`(nr INTEGER PRIMARY KEY, name TEXT, fee TEXT)`, `(id INTEGER, name TEXT PRIMARY KEY, fee TEXT)`, 3},
		"no key they share": {`(nr INTEGER PRIMARY KEY, name TEXT, fee TEXT)`, `(id INTEGER PRIMARY KEY, name TEXT, fee TEXT)`, 6},
		"no key at all":     {`(id INTEGER, name TEXT, fee TEXT)`, `(id INTEGER, name TEXT, fee TEXT)`, 2},
	} {
		t.Run(name, func(t *testing.T) {
			f := newScanFixture(t)
			other, otherDB := f.addDatabase("prod")
			f.monitorIn(f.db, "fees")
			f.monitorIn(other, "fees")
			mustExec(t, f.src, `CREATE TABLE fees `+c.a)
			mustExec(t, otherDB, `CREATE TABLE fees `+c.b)
			mustExec(t, f.src, `INSERT INTO fees`+values)
			mustExec(t, otherDB, `INSERT INTO fees`+values)
			mustExec(t, otherDB, `UPDATE fees SET fee = '9' WHERE name = 'b'`)
			res, err := f.svc.CompareDatabases(f.ctx, f.db, other)
			if err != nil {
				t.Fatal(err)
			}
			if len(res) != 1 || len(res[0].Rows) != c.want {
				t.Fatalf("got %+v, want %d differences", res, c.want)
			}
		})
	}
}

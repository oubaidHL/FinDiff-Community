// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package adapters_test

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/adapters/registry"
	"github.com/networkini/findiff/backend/internal/rolegen"
)

const oracleAddress = "@localhost:1522/FREEPDB1"

func execAll(t *testing.T, db *sql.DB, statements ...string) {
	t.Helper()
	for _, q := range statements {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

func readStatistics(t *testing.T, engine, dsn string, jobs ...string) *adapters.StatisticsReport {
	t.Helper()
	return readWatched(t, engine, dsn, nil, jobs...)
}

func readWatched(t *testing.T, engine, dsn string, watched []string, jobs ...string) *adapters.StatisticsReport {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	a, err := registry.New(engine, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	r, err := a.(adapters.StatisticsReader).ReadStatistics(ctx, adapters.StatisticsRequest{RunsSince: time.Now().Add(-24 * time.Hour), Jobs: jobs, Watched: watched})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// checkCut reads with room for one table only. The watched one has to be there all the same.
func checkCut(t *testing.T, engine, dsn, watched string) *adapters.StatisticsReport {
	t.Helper()
	objects, runs := common.StatsObjectLimit, common.StatsRunLimit
	common.StatsObjectLimit, common.StatsRunLimit = 1, 1
	defer func() { common.StatsObjectLimit, common.StatsRunLimit = objects, runs }()
	r := readWatched(t, engine, dsn, []string{watched, "no.such_table"})
	times := map[string]int{}
	for _, o := range r.Objects {
		times[o.Table+" "+o.Kind+" "+o.Name]++
	}
	if times[watched+" table "] != 1 {
		t.Errorf("the watched table is there %d times", times[watched+" table "])
	}
	for k, n := range times {
		if n > 1 {
			t.Errorf("%s is there %d times", k, n)
		}
	}
	if !slices.ContainsFunc(r.Gaps, func(g adapters.StatisticsGap) bool { return g.Part == "truncated_tables" }) {
		t.Errorf("nothing says that the list was cut: %+v", r.Gaps)
	}
	return r
}

func statsOf(t *testing.T, r *adapters.StatisticsReport, table, kind, name string) adapters.StatisticsObject {
	t.Helper()
	for _, o := range r.Objects {
		if o.Table == table && o.Kind == kind && o.Name == name {
			return o
		}
	}
	t.Fatalf("no %s %q of %s in %+v", kind, name, table, r.Objects)
	return adapters.StatisticsObject{}
}

func recent(t *testing.T, o adapters.StatisticsObject) {
	t.Helper()
	if o.LastAnalyzed == nil || time.Since(*o.LastAnalyzed).Abs() > 10*time.Minute {
		t.Errorf("%s %s: last gathered %v, want a moment ago", o.Table, o.Name, o.LastAnalyzed)
	}
}

// runGenerated runs what the read-only role generator writes, the way a DBA would.
func runGenerated(t *testing.T, admin *sql.DB, engine string, tables ...string) {
	t.Helper()
	res, err := rolegen.Generate(engine, "stats_probe", tables)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.ReplaceAll(res.SQL, rolegen.PlaceholderPassword, "Probe!2026"), "\n") {
		if line = strings.TrimSuffix(strings.TrimSpace(line), ";"); line != "" && !strings.HasPrefix(line, "--") {
			execAll(t, admin, line)
		}
	}
}

func TestOracleStatistics(t *testing.T) {
	sys := rawSQLOpen(t, "oracle", "oracle://sys:findiff"+oracleAddress+"?dba+privilege=sysdba") // only SYS may give rights on its views
	defer sys.Close()
	admin := rawSQLOpen(t, "oracle", "oracle://system:findiff"+oracleAddress)
	defer admin.Close()
	for _, u := range []string{"statlab", "stats_probe", "stats_small"} {
		_, _ = admin.Exec("DROP USER " + u + " CASCADE")
	}
	execAll(t, admin,
		`CREATE USER statlab IDENTIFIED BY statlab QUOTA UNLIMITED ON users`,
		`GRANT CREATE SESSION, CREATE TABLE, CREATE PROCEDURE, CREATE JOB TO statlab`,
		`CREATE TABLE statlab.sales(id NUMBER PRIMARY KEY, region VARCHAR2(20), sold DATE) PARTITION BY RANGE(sold)
		   (PARTITION p2025 VALUES LESS THAN (DATE '2026-01-01'), PARTITION p2026 VALUES LESS THAN (DATE '2027-01-01'))`,
		`INSERT INTO statlab.sales SELECT level, 'r' || MOD(level, 5), DATE '2025-06-01' + MOD(level, 400) FROM dual CONNECT BY level <= 20000`,
		`CREATE TABLE statlab.never_done AS SELECT level id FROM dual CONNECT BY level <= 10`,
		`CREATE TABLE statlab.locked_one AS SELECT level id FROM dual CONNECT BY level <= 10`,
		`CREATE TABLE statlab.fresh AS SELECT level id FROM dual CONNECT BY level <= 10`,
		`CREATE TABLE statlab.quiet(id NUMBER PRIMARY KEY)`, `INSERT INTO statlab.quiet SELECT level FROM dual CONNECT BY level <= 10`,
		`BEGIN dbms_stats.gather_table_stats('STATLAB', 'QUIET'); END;`,
		// Nobody gathered here: H1 has a row, H2 never had one.
		`CREATE TABLE statlab.halves(id NUMBER) SEGMENT CREATION DEFERRED PARTITION BY RANGE(id) SUBPARTITION BY HASH(id) SUBPARTITIONS 2
		   (PARTITION h1 VALUES LESS THAN (10), PARTITION h2 VALUES LESS THAN (20))`,
		`INSERT INTO statlab.halves SELECT level FROM dual CONNECT BY level <= 9`,
		`CREATE TABLE statlab.ranges(id NUMBER) SEGMENT CREATION DEFERRED PARTITION BY RANGE(id) (PARTITION r1 VALUES LESS THAN (10), PARTITION r2 VALUES LESS THAN (20))`,
		`INSERT INTO statlab.ranges VALUES (1)`,
		`CREATE GLOBAL TEMPORARY TABLE statlab.scratch(id NUMBER)`,
		`BEGIN dbms_stats.delete_table_stats('STATLAB', 'NEVER_DONE'); dbms_stats.lock_table_stats('STATLAB', 'LOCKED_ONE');
		   dbms_stats.set_table_prefs('STATLAB', 'SALES', 'INCREMENTAL', 'TRUE');
		   dbms_stats.gather_table_stats('STATLAB', 'SALES'); dbms_stats.gather_table_stats('STATLAB', 'FRESH'); END;`,
		`UPDATE statlab.sales SET region = 'x' WHERE id <= 15000`,
		`BEGIN dbms_stats.flush_database_monitoring_info; END;`,
		`BEGIN dbms_stats.gather_table_stats('STATLAB', 'LOCKED_ONE'); EXCEPTION WHEN OTHERS THEN NULL; END;`,
		`BEGIN dbms_stats.gather_table_stats('SYS', 'NOT_THERE'); EXCEPTION WHEN OTHERS THEN NULL; END;`, // like the failures inside Oracle's own job
		`CREATE PROCEDURE statlab.nightly AS BEGIN dbms_stats.gather_table_stats('STATLAB', 'LOCKED_ONE'); END;`,
		// NIGHTLY_STATS calls a procedure, DIRECT_STATS calls DBMS_STATS itself, UNRELATED does neither.
		`BEGIN
		   dbms_scheduler.create_job(job_name => 'STATLAB.NIGHTLY_STATS', job_type => 'PLSQL_BLOCK', job_action => 'begin nightly; end;', repeat_interval => 'FREQ=DAILY;BYHOUR=3', enabled => FALSE);
		   dbms_scheduler.create_job(job_name => 'STATLAB.DIRECT_STATS', job_type => 'PLSQL_BLOCK', job_action => 'begin dbms_stats.gather_table_stats(''STATLAB'', ''FRESH''); end;', repeat_interval => 'FREQ=DAILY;BYHOUR=3', enabled => FALSE);
		   dbms_scheduler.create_job(job_name => 'STATLAB.UNRELATED', job_type => 'PLSQL_BLOCK', job_action => 'begin null; end;', repeat_interval => 'FREQ=DAILY;BYHOUR=3', enabled => FALSE);
		   dbms_scheduler.run_job('STATLAB.NIGHTLY_STATS', FALSE); dbms_scheduler.run_job('STATLAB.DIRECT_STATS', FALSE); dbms_scheduler.run_job('STATLAB.UNRELATED', FALSE);
		 END;`)
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(time.Second) {
		var n int
		if err := admin.QueryRow(`SELECT COUNT(*) FROM dba_scheduler_job_run_details WHERE owner = 'STATLAB' AND actual_start_date > SYSTIMESTAMP - INTERVAL '2' MINUTE`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n >= 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the scheduler jobs did not run")
		}
	}

	check := func(t *testing.T, r *adapters.StatisticsReport) {
		t.Helper()
		sales := statsOf(t, r, "STATLAB.SALES", adapters.StatsTable, "")
		recent(t, sales)
		if !sales.Stale || sales.Missing || !sales.Incremental || sales.NumRows == nil || *sales.NumRows != 20000 || sales.Changes == nil || *sales.Changes != 15000 {
			t.Errorf("sales: %+v", sales)
		}
		if p := statsOf(t, r, "STATLAB.SALES", adapters.StatsPartition, "P2025"); !p.Stale || p.LastAnalyzed == nil {
			t.Errorf("partition: %+v", p)
		}
		if o := statsOf(t, r, "STATLAB.NEVER_DONE", adapters.StatsTable, ""); !o.Missing || o.LastAnalyzed != nil {
			t.Errorf("never_done: %+v", o)
		}
		for name, missing := range map[string]bool{"R1": true, "R2": false} {
			if o := statsOf(t, r, "STATLAB.RANGES", adapters.StatsPartition, name); o.Missing != missing {
				t.Errorf("%s: %+v", name, o)
			}
		}
		used := 0
		for _, o := range r.Objects {
			if o.Table == "STATLAB.HALVES" && o.Name != "" && o.Missing {
				used++
				if !strings.HasPrefix(o.Name, "H1") {
					t.Errorf("never used: %+v", o)
				}
			}
		}
		if used == 0 {
			t.Error("no subpartition of HALVES is missing")
		}
		if o := statsOf(t, r, "STATLAB.LOCKED_ONE", adapters.StatsTable, ""); o.Locked != "ALL" {
			t.Errorf("locked_one: %+v", o)
		}
		if o := statsOf(t, r, "STATLAB.FRESH", adapters.StatsTable, ""); o.Stale || o.Missing || o.Locked != "" || !o.Unchanged {
			t.Errorf("fresh: %+v", o)
		}
		indexes := 0
		for _, o := range r.Objects {
			if o.Kind == adapters.StatsIndex && o.Table == "STATLAB.QUIET" && !o.Unchanged {
				t.Errorf("the index of a table without changes: %+v", o)
			}
			if o.Kind == adapters.StatsIndex && o.Table == "STATLAB.SALES" {
				indexes++
			}
			if strings.HasSuffix(o.Table, ".SCRATCH") || strings.HasPrefix(o.Table, "SYS.") {
				t.Errorf("unwanted %+v", o)
			}
		}
		if indexes != 1 {
			t.Errorf("%d indexes of sales", indexes)
		}
	}
	checkRuns := func(t *testing.T, r *adapters.StatisticsReport) {
		t.Helper()
		if !r.RunsKnown {
			t.Error("the runs are not known")
		}
		want := map[string]string{
			"gather gather_table_stats STATLAB.LOCKED_ONE": adapters.RunFailed,
			"gather gather_table_stats STATLAB.SALES":      adapters.RunCompleted,
			"scheduler STATLAB.NIGHTLY_STATS ":             adapters.RunFailed,
			"scheduler STATLAB.DIRECT_STATS ":              adapters.RunCompleted,
		}
		for _, run := range r.Runs {
			key := run.Source + " " + run.Name + " " + run.Target
			if strings.HasPrefix(run.Target, "SYS") {
				t.Errorf("a run over a schema of Oracle: %+v", run)
			}
			if strings.Contains(key, "UNRELATED") {
				t.Errorf("a job that has nothing to do with statistics: %+v", run)
			}
			status, wanted := want[key]
			if !wanted {
				continue
			}
			delete(want, key)
			if run.Status != status || time.Since(run.Start).Abs() > 10*time.Minute || run.Seconds < 0 || run.Seconds > 600 {
				t.Errorf("%s: %+v", key, run)
			}
			if status == adapters.RunFailed && !strings.Contains(run.Error, "ORA-20005") {
				t.Errorf("%s: the error does not say why: %q", key, run.Error)
			}
		}
		if len(want) > 0 {
			t.Errorf("not found: %v in %+v", want, r.Runs)
		}
	}

	t.Run("with the generated grants", func(t *testing.T) {
		runGenerated(t, sys, "oracle", "STATLAB.FRESH")
		r := readStatistics(t, "oracle", "oracle://stats_probe:Probe!2026"+oracleAddress)
		check(t, r)
		checkRuns(t, r)
		if len(r.Gaps) > 0 {
			t.Errorf("gaps: %+v", r.Gaps)
		}
		if !slices.Contains(r.Settings, adapters.StatisticsSetting{Name: "auto optimizer stats collection", Value: "ENABLED"}) {
			t.Errorf("settings: %+v", r.Settings)
		}
	})

	t.Run("more than fits", func(t *testing.T) {
		// FRESH has no problem and few rows, so it stands behind the others.
		r := checkCut(t, "oracle", "oracle://stats_probe:Probe!2026"+oracleAddress, "STATLAB.FRESH")
		// The newest calls were made by hand. The runs of the jobs are found all the same.
		if !slices.ContainsFunc(r.Runs, func(run adapters.StatisticsRun) bool { return run.Source == adapters.RunFromGather && run.Job != "" }) {
			t.Errorf("no call made by a job in %+v", r.Runs)
		}
		if r.RunsKnown {
			t.Error("two lists were cut: nobody can say that a run did not take place")
		}
		r = checkCut(t, "oracle", "oracle://stats_probe:Probe!2026"+oracleAddress, "STATLAB.SALES")
		if o := statsOf(t, r, "STATLAB.SALES", adapters.StatsPartition, "P2025"); o.Changes == nil || !o.Stale {
			t.Errorf("partition: %+v", o)
		}
		for _, o := range r.Objects {
			if o.Table == "STATLAB.SALES" && o.Kind == adapters.StatsIndex && o.Unchanged {
				t.Errorf("the index of a changed table: %+v", o)
			}
		}
	})

	t.Run("with the catalogue role", func(t *testing.T) {
		execAll(t, admin, `DROP USER stats_probe CASCADE`, `CREATE USER stats_probe IDENTIFIED BY "Probe!2026"`, `GRANT CREATE SESSION, SELECT_CATALOG_ROLE TO stats_probe`)
		r := readStatistics(t, "oracle", "oracle://stats_probe:Probe!2026"+oracleAddress)
		check(t, r)
		checkRuns(t, r)
		if len(r.Gaps) > 0 {
			t.Errorf("gaps: %+v", r.Gaps)
		}
	})

	t.Run("with SELECT on the tables only", func(t *testing.T) {
		execAll(t, admin, `CREATE USER stats_small IDENTIFIED BY "Probe!2026"`, `GRANT CREATE SESSION TO stats_small`)
		for _, table := range []string{"SALES", "NEVER_DONE", "LOCKED_ONE", "FRESH", "QUIET", "HALVES", "RANGES"} {
			execAll(t, admin, `GRANT SELECT ON statlab.`+table+` TO stats_small`)
		}
		r := readStatistics(t, "oracle", "oracle://stats_small:Probe!2026"+oracleAddress)
		check(t, r)
		if r.RunsKnown {
			t.Error("the runs cannot be known")
		}
		gaps := map[string]adapters.StatisticsGap{}
		for _, g := range r.Gaps {
			gaps[g.Part] = g
			if g.Error != "" {
				t.Errorf("gap with an error: %+v", g)
			}
		}
		if g := gaps["tables"]; !g.Partial || !slices.Contains(g.Grants, `GRANT SELECT ON SYS.DBA_TAB_STATISTICS TO "STATS_SMALL";`) {
			t.Errorf("tables: %+v", g)
		}
		if g := gaps["runs"]; g.Partial || !slices.Equal(g.Views, []string{"DBA_OPTSTAT_OPERATIONS"}) {
			t.Errorf("runs: %+v", g)
		}
		if g := gaps["auto_job"]; len(g.Views) != 2 {
			t.Errorf("auto_job: %+v", g)
		}
	})

	t.Run("jobs named by hand", func(t *testing.T) {
		r := readStatistics(t, "oracle", "oracle://system:findiff"+oracleAddress, "statlab.UNREL*")
		if !slices.ContainsFunc(r.Runs, func(run adapters.StatisticsRun) bool { return run.Name == "STATLAB.UNRELATED" }) {
			t.Error("the job is not in the list")
		}
	})
}

func TestPostgresStatistics(t *testing.T) {
	admin := rawSQLOpen(t, "pgx", "postgres://postgres:findiff@localhost:5433/findiff_demo?sslmode=disable")
	defer admin.Close()
	execAll(t, admin, `DROP SCHEMA IF EXISTS statlab CASCADE`, `CREATE SCHEMA statlab`)
	if _, err := admin.Exec(`DROP OWNED BY stats_probe`); err == nil {
		execAll(t, admin, `DROP ROLE stats_probe`)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(`DROP SCHEMA IF EXISTS statlab CASCADE`)
	})
	const flush = `SELECT pg_stat_force_next_flush()` // the counters are written with a delay otherwise
	execAll(t, admin,
		// autovacuum is off so that it does not get in between
		`CREATE TABLE statlab.stale(id int PRIMARY KEY, v text) WITH (autovacuum_enabled = false)`,
		`INSERT INTO statlab.stale SELECT g, 'a' FROM generate_series(1, 5000) g`, flush, `ANALYZE statlab.stale`,
		`UPDATE statlab.stale SET v = 'b' WHERE id <= 3000`,
		`CREATE TABLE statlab.never_done(id int) WITH (autovacuum_enabled = false)`, `INSERT INTO statlab.never_done SELECT generate_series(1, 100)`,
		`CREATE TABLE statlab.small(id int)`, `INSERT INTO statlab.small SELECT generate_series(1, 10)`,
		`CREATE TABLE statlab.empty(id int)`,
		`CREATE TABLE statlab.fresh(id int)`, `INSERT INTO statlab.fresh SELECT generate_series(1, 100)`, flush, `ANALYZE statlab.fresh`,
		`CREATE TABLE statlab.parted(id int) PARTITION BY RANGE (id)`,
		`CREATE TABLE statlab.parted_1 PARTITION OF statlab.parted FOR VALUES FROM (0) TO (1000)`,
		`INSERT INTO statlab.parted SELECT generate_series(1, 900)`, `ANALYZE statlab.parted_1`)
	runGenerated(t, admin, "postgres", "statlab.stale", "statlab.never_done", "statlab.empty", "statlab.small", "statlab.fresh", "statlab.parted", "statlab.parted_1")
	execAll(t, admin, flush)

	// Somebody changes tables at the same time: reading must not wait for that.
	tx, err := admin.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`LOCK TABLE statlab.never_done, statlab.small, statlab.parted IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	const probe = "postgres://stats_probe:Probe%212026@localhost:5433/findiff_demo?sslmode=disable"
	r := readStatistics(t, "postgres", probe)
	if o := statsOf(t, r, "statlab.small", adapters.StatsTable, ""); o.Missing {
		t.Errorf("autovacuum does not look at a table this small: %+v", o)
	}
	cut := checkCut(t, "postgres", probe, "statlab.parted")
	recent(t, statsOf(t, cut, "statlab.parted", adapters.StatsPartition, "statlab.parted_1"))
	o := statsOf(t, r, "statlab.stale", adapters.StatsTable, "")
	recent(t, o)
	if !o.Stale || o.Missing || !o.AutoOff || o.Changes == nil || *o.Changes != 3000 || o.StaleAfter == nil || *o.StaleAfter != 550 {
		t.Errorf("stale: %+v", o)
	}
	if o := statsOf(t, r, "statlab.never_done", adapters.StatsTable, ""); !o.Missing {
		t.Errorf("never_done: %+v", o)
	}
	if o := statsOf(t, r, "statlab.empty", adapters.StatsTable, ""); o.Missing {
		t.Errorf("empty: %+v", o)
	}
	if o := statsOf(t, r, "statlab.fresh", adapters.StatsTable, ""); o.Missing || o.Stale || o.AutoOff || !o.Unchanged {
		t.Errorf("fresh: %+v", o)
	}
	if o := statsOf(t, r, "statlab.parted", adapters.StatsTable, ""); !o.Missing {
		t.Errorf("parted: %+v", o)
	}
	recent(t, statsOf(t, r, "statlab.parted", adapters.StatsPartition, "statlab.parted_1"))
	if len(r.Gaps) > 0 || r.RunsKnown || len(r.Settings) != 2 {
		t.Errorf("%+v", r)
	}
}

func TestMSSQLStatistics(t *testing.T) {
	admin := rawSQLOpen(t, "sqlserver", "sqlserver://sa:Findiff!2026@localhost:1434?database=findiff_demo&encrypt=disable")
	defer admin.Close()
	for _, q := range []string{`DROP USER stats_probe`, `DROP LOGIN stats_probe`} {
		_, _ = admin.Exec(q)
	}
	execAll(t, admin,
		`DROP TABLE IF EXISTS stat_stale, stat_never, stat_fresh, stat_hidden`,
		`CREATE TABLE stat_stale(id int PRIMARY KEY, v int)`, `CREATE TABLE stat_never(id int PRIMARY KEY)`,
		`CREATE TABLE stat_fresh(id int PRIMARY KEY)`, `CREATE TABLE stat_hidden(id int PRIMARY KEY)`,
		`INSERT INTO stat_stale SELECT TOP 5000 ROW_NUMBER() OVER (ORDER BY (SELECT 1)), 1 FROM sys.all_columns a CROSS JOIN sys.all_columns b`,
		`INSERT INTO stat_never SELECT id FROM stat_stale`, `INSERT INTO stat_fresh SELECT id FROM stat_stale`,
		`DROP TABLE IF EXISTS stat_columns`, `CREATE TABLE stat_columns(id int)`, `INSERT INTO stat_columns SELECT id FROM stat_stale`,
		`CREATE CLUSTERED COLUMNSTORE INDEX cci ON stat_columns`, `UPDATE STATISTICS stat_columns WITH FULLSCAN`,
		`CREATE STATISTICS st_v ON stat_stale(v) WITH NORECOMPUTE`,
		`UPDATE STATISTICS stat_stale`, `UPDATE STATISTICS stat_fresh`,
		`UPDATE STATISTICS stat_stale st_v WITH NORECOMPUTE`,
		`UPDATE stat_stale SET v = 2 WHERE id <= 4000`)
	t.Cleanup(func() {
		_, _ = admin.Exec(`DROP TABLE IF EXISTS stat_stale, stat_never, stat_fresh, stat_hidden, stat_columns`)
	})
	runGenerated(t, admin, "mssql", "dbo.stat_stale", "dbo.stat_never", "dbo.stat_fresh", "dbo.stat_columns")

	const probe = "sqlserver://stats_probe:Probe!2026@localhost:1434?database=findiff_demo&encrypt=disable"
	checkCut(t, "mssql", probe, "dbo.stat_fresh")
	r := readStatistics(t, "mssql", probe)
	statsOf(t, r, "dbo.stat_columns", adapters.StatsTable, "")
	for _, o := range r.Objects {
		if o.Table == "dbo.stat_columns" && o.Missing {
			t.Errorf("nobody can gather statistics for a columnstore index: %+v", o)
		}
	}
	recent(t, statsOf(t, r, "dbo.stat_stale", adapters.StatsTable, ""))
	if o := statsOf(t, r, "dbo.stat_stale", adapters.StatsColumns, "st_v"); !o.Stale || !o.AutoOff || o.Changes == nil || *o.Changes != 4000 || *o.StaleAfter != 1500 {
		t.Errorf("st_v: %+v", o)
	}
	never := false
	for _, o := range r.Objects {
		never = never || o.Table == "dbo.stat_never" && o.Kind == adapters.StatsIndex && o.Missing
		if o.Table == "dbo.stat_fresh" && (o.Stale || o.Missing || o.AutoOff || !o.Unchanged) {
			t.Errorf("fresh: %+v", o)
		}
	}
	if !never {
		t.Errorf("stat_never is not missing: %+v", r.Objects)
	}
	if len(r.Gaps) > 0 || len(r.Settings) != 3 {
		t.Errorf("%+v %+v", r.Gaps, r.Settings)
	}
}

func TestMySQLStatistics(t *testing.T) {
	for engine, port := range map[string]string{"mysql": "3307", "mariadb": "3308"} {
		t.Run(engine, func(t *testing.T) {
			address := "@tcp(localhost:" + port + ")/findiff_demo"
			admin := rawSQLOpen(t, "mysql", "root:findiff"+address)
			defer admin.Close()
			execAll(t, admin, `DROP USER IF EXISTS stats_probe`, `DROP USER IF EXISTS stats_small`,
				`DROP TABLE IF EXISTS stat_one, stat_never, stat_manual, stat_parts`,
				`CREATE TABLE stat_one(id int PRIMARY KEY)`, `INSERT INTO stat_one VALUES (1), (2), (3)`, `ANALYZE TABLE stat_one`,
				`CREATE TABLE stat_manual(id int PRIMARY KEY) STATS_AUTO_RECALC=0`,
				`CREATE TABLE stat_parts(id int PRIMARY KEY) PARTITION BY HASH(id) PARTITIONS 2`, `ANALYZE TABLE stat_parts`,
				`CREATE TABLE stat_never(id int PRIMARY KEY) STATS_AUTO_RECALC=0`, `INSERT INTO stat_never VALUES (1)`,
				`DELETE FROM mysql.innodb_table_stats WHERE database_name = 'findiff_demo' AND table_name = 'stat_never'`)
			t.Cleanup(func() { _, _ = admin.Exec(`DROP TABLE IF EXISTS stat_one, stat_never, stat_manual, stat_parts`) })
			runGenerated(t, admin, engine, "findiff_demo.stat_one", "findiff_demo.stat_never", "findiff_demo.stat_manual", "findiff_demo.stat_parts")

			// MySQL 8 would keep what is read about a table for a day, for every session.
			execAll(t, admin, `DROP TABLE IF EXISTS stat_cache`, `CREATE TABLE stat_cache(id int PRIMARY KEY)`, `GRANT SELECT ON findiff_demo.stat_cache TO stats_probe`)
			readStatistics(t, engine, "stats_probe:Probe!2026"+address)
			execAll(t, admin, `INSERT INTO stat_cache VALUES (1), (2), (3)`, `ANALYZE TABLE stat_one`)
			if engine == "mysql" {
				var kept int
				if err := admin.QueryRow(`SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = 'findiff_demo' AND table_name = 'stat_cache' AND update_time IS NULL`).Scan(&kept); err != nil || kept != 0 {
					t.Errorf("another session sees the table as FinDiff read it: %d %v", kept, err)
				}
			}
			execAll(t, admin, `DROP TABLE stat_cache`)
			checkCut(t, engine, "stats_probe:Probe!2026"+address, "findiff_demo.stat_never")
			r := readStatistics(t, engine, "stats_probe:Probe!2026"+address)
			recent(t, statsOf(t, r, "findiff_demo.stat_one", adapters.StatsTable, ""))
			if o := statsOf(t, r, "findiff_demo.stat_never", adapters.StatsTable, ""); !o.Missing {
				t.Errorf("never: %+v", o)
			}
			if o := statsOf(t, r, "findiff_demo.stat_manual", adapters.StatsTable, ""); !o.AutoOff {
				t.Errorf("manual: %+v", o)
			}
			recent(t, statsOf(t, r, "findiff_demo.stat_parts", adapters.StatsPartition, "p0"))
			if len(r.Gaps) > 0 {
				t.Errorf("gaps: %+v", r.Gaps)
			}

			execAll(t, admin, `CREATE USER stats_small IDENTIFIED BY 'Probe!2026'`, `GRANT SELECT ON findiff_demo.stat_one TO stats_small`)
			r = readStatistics(t, engine, "stats_small:Probe!2026"+address)
			if len(r.Gaps) != 1 || !slices.Equal(r.Gaps[0].Grants, []string{"GRANT SELECT ON mysql.innodb_table_stats TO 'stats_small'@'%';"}) {
				t.Errorf("gaps: %+v", r.Gaps)
			}
			if o := statsOf(t, r, "findiff_demo.stat_one", adapters.StatsTable, ""); o.Missing {
				t.Errorf("not readable is not missing: %+v", o)
			}
		})
	}
}

// SPDX-License-Identifier: AGPL-3.0-only

package oracle

import (
	"context"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
)

const (
	statsTimeFormat = "2006-01-02 15:04:05"
	// changesLimit keeps a very large database from filling the memory.
	changesLimit = 50_000

	// userSchemas leaves out the schemas that Oracle maintains itself.
	userSchemas = `%s NOT IN (SELECT username FROM all_users WHERE oracle_maintained = 'Y')`
	// targetOwner is the schema in "OWNER"."TABLE", or whatever else the target says.
	targetOwner = `NVL(REGEXP_SUBSTR(%s, '[^".]+'), ' ')`
)

// StatisticsViews are the views behind ReadStatistics. The ones with an ALL_ twin can be done
// without: the twin shows the objects that the login may read.
var StatisticsViews = []string{
	"DBA_TAB_STATISTICS", "DBA_IND_STATISTICS", "DBA_TABLES", "DBA_INDEXES", "DBA_TAB_PARTITIONS", "DBA_TAB_SUBPARTITIONS",
	"DBA_TAB_MODIFICATIONS", "DBA_TAB_STAT_PREFS",
	"DBA_OPTSTAT_OPERATIONS", "DBA_OPTSTAT_OPERATION_TASKS", "DBA_AUTOTASK_CLIENT", "DBA_AUTOTASK_JOB_HISTORY",
	"DBA_SCHEDULER_JOBS", "DBA_SCHEDULER_PROGRAMS", "DBA_SCHEDULER_JOB_RUN_DETAILS", "DBA_DEPENDENCIES",
}

// dateUTC is a DATE, which is in the time of the database server, as text in UTC.
func dateUTC(col string) string {
	return `TO_CHAR(CAST(SYS_EXTRACT_UTC(SYSTIMESTAMP) AS DATE) - (SYSDATE - ` + col + `), 'YYYY-MM-DD HH24:MI:SS')`
}

func timestampUTC(col string) string {
	return `TO_CHAR(SYS_EXTRACT_UTC(` + col + `), 'YYYY-MM-DD HH24:MI:SS')`
}

func intervalSeconds(col string) string {
	return fmt.Sprintf(`EXTRACT(DAY FROM %[1]s) * 86400 + EXTRACT(HOUR FROM %[1]s) * 3600 + EXTRACT(MINUTE FROM %[1]s) * 60 + EXTRACT(SECOND FROM %[1]s)`, col)
}

func utcTime(v interface{}) *time.Time {
	t, err := time.Parse(statsTimeFormat, common.Text(v))
	if err != nil {
		return nil
	}
	return &t
}

type statsReading struct {
	a       *Adapter
	report  *adapters.StatisticsReport
	login   string
	watched []string
}

// notAllowed tells a missing right from any other failure. Oracle hides what a login may not read
// behind "does not exist".
func notAllowed(err error) bool {
	for _, code := range []string{"ORA-00942", "ORA-01031", "ORA-41900"} {
		if strings.Contains(err.Error(), code) {
			return true
		}
	}
	return false
}

// read runs a query on DBA_ views. When the login may not read them it tries the ALL_ views, if
// there are any, and notes what is missing. ok is false when nothing could be read.
func (r *statsReading) read(ctx context.Context, part string, hasAll bool, query string, args ...any) (rows []map[string]interface{}, ok bool, err error) {
	rows, err = common.SelectMaps(ctx, r.a.db, query, args...)
	if err == nil {
		return rows, true, nil
	}
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	gap := adapters.StatisticsGap{Part: part}
	if notAllowed(err) {
		gap.Views = r.missingViews(ctx, query)
		for _, v := range gap.Views {
			gap.Grants = append(gap.Grants, fmt.Sprintf(`GRANT SELECT ON SYS.%s TO %s;`, v, quoteIdent(r.login)))
		}
		if hasAll {
			rows, err = common.SelectMaps(ctx, r.a.db, strings.ReplaceAll(query, "dba_", "all_"), args...)
			gap.Partial, ok = err == nil, err == nil
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		if len(gap.Views) == 0 {
			gap.Error = err.Error()
		}
	}
	r.note(gap)
	return rows, ok, nil
}

// note keeps one gap per part, however many queries the part needs.
func (r *statsReading) note(gap adapters.StatisticsGap) {
	for i := range r.report.Gaps {
		g := &r.report.Gaps[i]
		if g.Part != gap.Part {
			continue
		}
		for n, v := range gap.Views {
			if !slices.Contains(g.Views, v) {
				g.Views, g.Grants = append(g.Views, v), append(g.Grants, gap.Grants[n])
			}
		}
		g.Partial = g.Partial && gap.Partial
		if g.Error == "" {
			g.Error = gap.Error
		}
		return
	}
	r.report.Gaps = append(r.report.Gaps, gap)
}

var dbaView = regexp.MustCompile(`\bdba_\w+`)

// missingViews asks for each view of a query on its own, because older versions do not say which one
// was refused.
func (r *statsReading) missingViews(ctx context.Context, query string) []string {
	var missing []string
	for _, v := range dbaView.FindAllString(query, -1) {
		name := strings.ToUpper(v)
		if slices.Contains(missing, name) {
			continue
		}
		if _, err := common.SelectMaps(ctx, r.a.db, `SELECT 1 FROM `+v+` WHERE 1 = 0`); err != nil && notAllowed(err) {
			missing = append(missing, name)
		}
	}
	return missing
}

// cut keeps the first limit rows and notes that there were more.
func (r *statsReading) cut(rows []map[string]interface{}, limit int, part string) ([]map[string]interface{}, bool) {
	if len(rows) <= limit {
		return rows, false
	}
	r.note(adapters.StatisticsGap{Part: "truncated_" + part, Partial: true})
	return rows[:limit], true
}

// ReadStatistics implements adapters.StatisticsReader.
func (a *Adapter) ReadStatistics(ctx context.Context, want adapters.StatisticsRequest) (*adapters.StatisticsReport, error) {
	r := &statsReading{a: a, watched: want.Watched, report: &adapters.StatisticsReport{}}
	who, err := common.SelectMaps(ctx, a.db, `SELECT USER AS login FROM dual`)
	if err != nil {
		return nil, fmt.Errorf("reading the statistics: %w", err)
	}
	if len(who) > 0 {
		r.login = common.Text(who[0]["LOGIN"])
	}
	for _, step := range []func(context.Context) error{
		r.objects,
		func(ctx context.Context) error { return r.operations(ctx, want.RunsSince) },
		func(ctx context.Context) error { return r.automaticJob(ctx, want.RunsSince) },
		func(ctx context.Context) error { return r.scheduledJobs(ctx, want.RunsSince, want.Jobs) },
	} {
		if err := step(ctx); err != nil {
			return nil, fmt.Errorf("reading the statistics: %w", err)
		}
	}
	return r.report, nil
}

// list reads rows that are about tables: the first ones, and those of the watched tables in any case.
// query ends with its conditions; name is the full name of the table in it.
func (r *statsReading) list(ctx context.Context, part, query, name, order string, limit int) (rows []map[string]interface{}, ok, cut bool, err error) {
	rows, cut, err = common.Listed(limit, r.watched, func(names []string) (rows []map[string]interface{}, err error) {
		more, args := "", []any(nil)
		if len(names) > 0 {
			more, args = common.InNames(name, names, 1, func(i int) string { return fmt.Sprintf(":%d", i) })
			more = " AND " + more
		}
		rows, ok, err = r.read(ctx, part, true, query+more+` ORDER BY `+order+` FETCH FIRST `+fmt.Sprint(limit+1)+` ROWS ONLY`, args...)
		return rows, err
	}, func(row map[string]interface{}) string {
		return oracleKey(row, "OWNER", "TABLE_NAME", "PARTITION_NAME", "SUBPARTITION_NAME", "INDEX_NAME")
	})
	if cut {
		r.note(adapters.StatisticsGap{Part: "truncated_" + part, Partial: true})
	}
	return rows, ok, cut, err
}

const problemsFirst = `CASE WHEN s.last_analyzed IS NULL OR s.stale_stats = 'YES' OR s.stattype_locked IS NOT NULL THEN 0 ELSE 1 END, s.num_rows DESC NULLS LAST`

// objects reads tables, partitions and indexes. The statistics of temporary tables are left out:
// their rows belong to one session.
func (r *statsReading) objects(ctx context.Context) error {
	columns := `s.num_rows, s.stale_stats, s.stattype_locked, ` + dateUTC("s.last_analyzed") + ` AS last_analyzed`

	tables, ok, _, err := r.list(ctx, "tables", `
		SELECT s.owner, s.table_name, t.segment_created, `+columns+`
		FROM dba_tab_statistics s
		JOIN dba_tables t ON t.owner = s.owner AND t.table_name = s.table_name
		WHERE s.object_type = 'TABLE' AND t.temporary = 'N' AND s.table_name NOT LIKE 'BIN$%' AND `+fmt.Sprintf(userSchemas, "s.owner"), `s.owner || '.' || s.table_name`, problemsFirst, common.StatsObjectLimit)
	if err != nil {
		return err
	}
	if !ok { // without the list of tables there is nothing to show
		gap := r.report.Gaps[len(r.report.Gaps)-1]
		return fmt.Errorf("the list of tables could not be read (%s %s)", strings.Join(gap.Views, ", "), gap.Error)
	}

	// Temporary tables have no partitions.
	parts, _, _, err := r.list(ctx, "partitions", `
		SELECT s.owner, s.table_name, s.partition_name, s.subpartition_name, `+columns+`
		FROM dba_tab_statistics s
		WHERE s.object_type IN ('PARTITION', 'SUBPARTITION') AND s.table_name NOT LIKE 'BIN$%' AND `+fmt.Sprintf(userSchemas, "s.owner"), `s.owner || '.' || s.table_name`, problemsFirst, common.StatsObjectLimit)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(parts, func(row map[string]interface{}) bool { return row["LAST_ANALYZED"] == nil }) {
		// Read on their own: Oracle takes a millisecond for each partition to join them.
		unused := map[string]bool{}
		for _, q := range []string{
			`SELECT s.table_owner AS owner, s.table_name, s.partition_name, NULL AS subpartition_name FROM dba_tab_partitions s`,
			`SELECT s.table_owner AS owner, s.table_name, s.partition_name, s.subpartition_name FROM dba_tab_subpartitions s`,
		} {
			rows, _, _, err := r.list(ctx, "partitions", q+` WHERE s.segment_created = 'NO' AND s.last_analyzed IS NULL AND `+fmt.Sprintf(userSchemas, "s.table_owner"),
				`s.table_owner || '.' || s.table_name`, `s.table_owner, s.table_name`, changesLimit)
			if err != nil {
				return err
			}
			for _, row := range rows {
				unused[oracleKey(row, "OWNER", "TABLE_NAME", "PARTITION_NAME", "SUBPARTITION_NAME")] = true
			}
		}
		for _, row := range parts {
			if unused[oracleKey(row, "OWNER", "TABLE_NAME", "PARTITION_NAME", "SUBPARTITION_NAME")] {
				row["SEGMENT_CREATED"] = "NO"
			}
		}
	}

	indexes, _, _, err := r.list(ctx, "indexes", `
		SELECT s.table_owner AS owner, s.table_name, s.index_name, i.segment_created, `+columns+`
		FROM dba_ind_statistics s
		JOIN dba_indexes i ON i.owner = s.owner AND i.index_name = s.index_name
		WHERE s.object_type = 'INDEX' AND i.temporary = 'N' AND i.index_type NOT IN ('LOB', 'DOMAIN', 'CLUSTER')
		  AND s.table_name NOT LIKE 'BIN$%' AND `+fmt.Sprintf(userSchemas, "s.table_owner"), `s.table_owner || '.' || s.table_name`, problemsFirst, common.StatsObjectLimit)
	if err != nil {
		return err
	}
	if len(indexes) == 0 && slices.ContainsFunc(r.report.Gaps, func(g adapters.StatisticsGap) bool { return g.Part == "indexes" }) {
		// ALL_IND_STATISTICS stays empty for somebody who may only read the tables. ALL_INDEXES does
		// not, but it cannot tell stale or locked.
		indexes, _, _, err = r.list(ctx, "indexes", `
			SELECT s.table_owner AS owner, s.table_name, s.index_name, s.segment_created, s.num_rows, `+dateUTC("s.last_analyzed")+` AS last_analyzed
			FROM all_indexes s
			WHERE s.temporary = 'N' AND s.index_type NOT IN ('LOB', 'DOMAIN', 'CLUSTER') AND s.table_name NOT LIKE 'BIN$%' AND `+fmt.Sprintf(userSchemas, "s.table_owner"), `s.table_owner || '.' || s.table_name`, `s.num_rows DESC NULLS FIRST`, common.StatsObjectLimit)
		if err != nil {
			return err
		}
	}

	changes, changesKnown, changesCut, err := r.list(ctx, "changes", `
		SELECT m.table_owner AS owner, m.table_name, m.partition_name, m.subpartition_name,
		       NVL(m.inserts, 0) + NVL(m.updates, 0) + NVL(m.deletes, 0) AS changes
		FROM dba_tab_modifications m
		WHERE `+fmt.Sprintf(userSchemas, "m.table_owner"), `m.table_owner || '.' || m.table_name`, `changes DESC`, changesLimit)
	if err != nil {
		return err
	}

	prefs, _, err := r.read(ctx, "preferences", true, `
		SELECT owner, table_name FROM dba_tab_stat_prefs WHERE preference_name = 'INCREMENTAL' AND preference_value = 'TRUE'`)
	if err != nil {
		return err
	}

	r.report.Objects = oracleObjects(tables, parts, indexes, changes, changesKnown && !changesCut, prefs)
	return nil
}

func oracleKey(row map[string]interface{}, columns ...string) string {
	names := make([]string, len(columns))
	for i, c := range columns {
		names[i] = common.Text(row[c])
	}
	return strings.Join(names, "\x1f")
}

// oracleObjects puts the rows of the views together. changesComplete says that a table without a row
// in the list of changes has had none.
func oracleObjects(tables, parts, indexes, changes []map[string]interface{}, changesComplete bool, prefs []map[string]interface{}) []adapters.StatisticsObject {
	changed := map[string]*int64{}
	for _, m := range changes {
		changed[oracleKey(m, "OWNER", "TABLE_NAME", "PARTITION_NAME", "SUBPARTITION_NAME")] = common.Whole(m["CHANGES"])
	}
	incremental := map[string]bool{}
	for _, p := range prefs {
		incremental[oracleKey(p, "OWNER", "TABLE_NAME")] = true
	}

	var out []adapters.StatisticsObject
	at := map[string]int{}
	unchanged := map[string]bool{}
	add := func(row map[string]interface{}, kind, name string) {
		o := adapters.StatisticsObject{
			Table: common.Text(row["OWNER"]) + "." + common.Text(row["TABLE_NAME"]), Kind: kind, Name: name,
			LastAnalyzed: utcTime(row["LAST_ANALYZED"]), NumRows: common.Whole(row["NUM_ROWS"]),
			Stale: common.Text(row["STALE_STATS"]) == "YES", Locked: common.Text(row["STATTYPE_LOCKED"]),
		}
		// A table or partition that never got a row takes no space, and has nothing to analyse.
		o.Missing = o.LastAnalyzed == nil && common.Text(row["SEGMENT_CREATED"]) != "NO"
		if kind != adapters.StatsIndex {
			o.Changes = changed[oracleKey(row, "OWNER", "TABLE_NAME", "PARTITION_NAME", "SUBPARTITION_NAME")]
			if o.Changes == nil && changesComplete && o.LastAnalyzed != nil {
				o.Changes = new(int64)
			}
			o.Unchanged = o.Changes == nil || *o.Changes == 0
			o.Incremental = kind == adapters.StatsTable && incremental[oracleKey(row, "OWNER", "TABLE_NAME")]
		} else {
			// Changes are counted for the table, not for its indexes. A table that is not in the list
			// has no known change either.
			known, listed := unchanged[o.Table]
			o.Unchanged = known || !listed
		}
		// From 19c on, statistics that Oracle keeps up while rows are changed ("real-time") are a
		// second row for the same table. The gathered ones are the older.
		key := o.Table + "\x1f" + kind + "\x1f" + name
		if i, twice := at[key]; twice {
			if o.LastAnalyzed != nil && (out[i].LastAnalyzed == nil || o.LastAnalyzed.Before(*out[i].LastAnalyzed)) {
				out[i] = o
			}
			return
		}
		if kind == adapters.StatsTable {
			unchanged[o.Table] = o.Unchanged
		}
		at[key] = len(out)
		out = append(out, o)
	}
	// A partitioned table, or a partition with subpartitions, takes no space of its own: it was used
	// when one of its parts was.
	used := map[string]bool{}
	for _, row := range parts {
		inUse := row["LAST_ANALYZED"] != nil || common.Text(row["SEGMENT_CREATED"]) != "NO"
		if common.Text(row["SUBPARTITION_NAME"]) != "" {
			partition := oracleKey(row, "OWNER", "TABLE_NAME", "PARTITION_NAME")
			used[partition] = used[partition] || inUse
		}
	}
	for _, row := range parts {
		if common.Text(row["SUBPARTITION_NAME"]) == "" {
			partition, table := oracleKey(row, "OWNER", "TABLE_NAME", "PARTITION_NAME"), oracleKey(row, "OWNER", "TABLE_NAME")
			inUse, divided := used[partition]
			if divided && !inUse {
				row["SEGMENT_CREATED"] = "NO"
			}
			used[table] = used[table] || row["LAST_ANALYZED"] != nil || common.Text(row["SEGMENT_CREATED"]) != "NO"
		}
	}
	for _, row := range tables {
		if inUse, divided := used[oracleKey(row, "OWNER", "TABLE_NAME")]; divided && !inUse {
			row["SEGMENT_CREATED"] = "NO"
		}
		add(row, adapters.StatsTable, "")
	}
	for _, row := range parts {
		if sub := common.Text(row["SUBPARTITION_NAME"]); sub != "" {
			add(row, adapters.StatsSubpartition, common.Text(row["PARTITION_NAME"])+"."+sub)
		} else {
			add(row, adapters.StatsPartition, common.Text(row["PARTITION_NAME"]))
		}
	}
	for _, row := range indexes {
		add(row, adapters.StatsIndex, common.Text(row["INDEX_NAME"]))
	}
	return out
}

// operations reads the calls of DBMS_STATS.GATHER_..., whoever made them. What is about
// the schemas of Oracle is left out: Oracle makes many such calls for itself, and the automatic job
// fails for a few objects of SYS every night.
func (r *statsReading) operations(ctx context.Context, since time.Time) error {
	read := func(more string) ([]map[string]interface{}, bool, bool, error) {
		rows, ok, err := r.read(ctx, "runs", false, `
			SELECT o.id, o.operation, o.target, o.job_name, o.status, o.notes,
			       `+timestampUTC("o.start_time")+` AS started, `+timestampUTC("o.end_time")+` AS ended,
			       `+intervalSeconds("(NVL(o.end_time, SYSTIMESTAMP) - o.start_time)")+` AS seconds
			FROM dba_optstat_operations o
			WHERE LOWER(o.operation) LIKE 'gather%' AND SYS_EXTRACT_UTC(o.start_time) >= TO_TIMESTAMP(:1, 'YYYY-MM-DD HH24:MI:SS')
			  AND `+fmt.Sprintf(userSchemas, fmt.Sprintf(targetOwner, "o.target"))+more+`
			ORDER BY o.start_time DESC FETCH FIRST `+fmt.Sprint(common.StatsRunLimit+1)+` ROWS ONLY`, since.UTC().Format(statsTimeFormat))
		if err != nil || !ok {
			return nil, ok, false, err
		}
		rows, cut := r.cut(rows, common.StatsRunLimit, "runs")
		return rows, true, cut, nil
	}
	rows, ok, cut, err := read("")
	if err != nil {
		return err
	}
	if !ok {
		return nil // the tasks need the same right
	}
	if cut {
		// Many calls by hand must not hide the nightly run, or it would seem that there was none.
		var byJobs []map[string]interface{}
		if byJobs, ok, cut, err = read(` AND (o.job_name IS NOT NULL OR LOWER(o.operation) LIKE '%auto%')`); err != nil {
			return err
		}
		listed := map[string]bool{}
		for _, row := range rows {
			listed[common.Text(row["ID"])] = true
		}
		for _, row := range byJobs {
			if !listed[common.Text(row["ID"])] {
				rows = append(rows, row)
			}
		}
	}
	r.report.RunsKnown = ok && !cut
	failed := map[string]string{}
	for _, row := range rows {
		run := oracleRun(row, adapters.RunFromGather)
		if run.Status == adapters.RunFailed || run.Status == adapters.RunTimedOut {
			failed[common.Text(row["ID"])] = run.Target
		}
		r.report.Runs = append(r.report.Runs, run)
	}

	// One call can finish and still have failed for some of its tables.
	tasks, _, err := r.read(ctx, "tasks", false, `
		SELECT t.opid AS id, o.operation, t.target, t.job_name, t.status, t.notes,
		       `+timestampUTC("t.start_time")+` AS started, `+timestampUTC("t.end_time")+` AS ended,
		       `+intervalSeconds("(NVL(t.end_time, SYSTIMESTAMP) - t.start_time)")+` AS seconds
		FROM dba_optstat_operation_tasks t
		JOIN dba_optstat_operations o ON o.id = t.opid
		WHERE t.status IN ('FAILED', 'TIMED OUT') AND SYS_EXTRACT_UTC(o.start_time) >= TO_TIMESTAMP(:1, 'YYYY-MM-DD HH24:MI:SS')
		  AND `+fmt.Sprintf(userSchemas, fmt.Sprintf(targetOwner, "t.target"))+`
		ORDER BY t.start_time DESC NULLS LAST FETCH FIRST `+fmt.Sprint(common.StatsRunLimit+1)+` ROWS ONLY`, since.UTC().Format(statsTimeFormat))
	if err != nil {
		return err
	}
	tasks, _ = r.cut(tasks, common.StatsRunLimit, "tasks")
	for _, row := range tasks {
		run := oracleRun(row, adapters.RunFromTask)
		if failed[common.Text(row["ID"])] == run.Target || run.Start.IsZero() {
			continue // said already by the call itself, or the call ended before its turn came
		}
		run.ID += ":" + run.Target
		r.report.Runs = append(r.report.Runs, run)
	}
	return nil
}

func oracleRun(row map[string]interface{}, source string) adapters.StatisticsRun {
	run := adapters.StatisticsRun{
		ID: source + ":" + common.Text(row["ID"]), Source: source, Name: common.Text(row["OPERATION"]),
		Target: plainName(common.Text(row["TARGET"])), Job: common.Text(row["JOB_NAME"]),
		RawStatus: common.Text(row["STATUS"]), Status: oracleStatus(common.Text(row["STATUS"])),
		End: utcTime(row["ENDED"]), Error: noteError(common.Text(row["NOTES"])),
	}
	if start := utcTime(row["STARTED"]); start != nil {
		run.Start = *start
	}
	if s := common.Whole(row["SECONDS"]); s != nil {
		run.Seconds = float64(*s)
	}
	if run.Status == adapters.RunRunning {
		run.End = nil
	}
	return run
}

func oracleStatus(s string) string {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "COMPLETED", "SUCCEEDED":
		return adapters.RunCompleted
	case "IN PROGRESS", "RUNNING", "PENDING":
		return adapters.RunRunning
	case "FAILED":
		return adapters.RunFailed
	case "TIMED OUT":
		return adapters.RunTimedOut
	case "STOPPED":
		return adapters.RunStopped
	}
	return adapters.RunOther
}

var (
	quotedNames = regexp.MustCompile(`^"[^"]*"(\."[^"]*")*$`)
	errorNote   = regexp.MustCompile(`(?s)<error>(.*?)</error>`)
	oracleError = regexp.MustCompile(`ORA-\d+: [^\n<]*`)
)

// plainName writes "OWNER"."TABLE" as OWNER.TABLE, the way FinDiff names tables.
func plainName(target string) string {
	if quotedNames.MatchString(target) {
		return strings.ReplaceAll(target, `"`, "")
	}
	return target
}

// noteError finds the error in the notes of a run, which are a piece of XML that can be cut off.
func noteError(notes string) string {
	if m := errorNote.FindStringSubmatch(notes); m != nil {
		return strings.TrimSpace(html.UnescapeString(m[1]))
	}
	return html.UnescapeString(oracleError.FindString(notes))
}

// automaticJob reads the job that Oracle runs in its maintenance windows.
func (r *statsReading) automaticJob(ctx context.Context, since time.Time) error {
	rows, _, err := r.read(ctx, "auto_job", false, `
		SELECT status FROM dba_autotask_client WHERE client_name = 'auto optimizer stats collection'`)
	if err != nil {
		return err
	}
	for _, row := range rows {
		status := common.Text(row["STATUS"])
		r.report.Settings = append(r.report.Settings, adapters.StatisticsSetting{Name: "auto optimizer stats collection", Value: status, Problem: status != "ENABLED"})
	}
	rows, _, err = r.read(ctx, "auto_job", false, `
		SELECT h.job_name, h.window_name, h.job_status AS status, h.job_error, h.job_info,
		       `+timestampUTC("h.job_start_time")+` AS started, `+intervalSeconds("h.job_duration")+` AS seconds
		FROM dba_autotask_job_history h
		WHERE h.client_name = 'auto optimizer stats collection' AND SYS_EXTRACT_UTC(h.job_start_time) >= TO_TIMESTAMP(:1, 'YYYY-MM-DD HH24:MI:SS')
		ORDER BY h.job_start_time DESC FETCH FIRST `+fmt.Sprint(common.StatsRunLimit)+` ROWS ONLY`, since.UTC().Format(statsTimeFormat))
	if err != nil {
		return err
	}
	for _, row := range rows {
		run := jobRun(row, common.Text(row["JOB_INFO"]), row["JOB_ERROR"])
		run.Source, run.Name, run.Target = adapters.RunFromAuto, "auto optimizer stats collection", ""
		run.Job = common.Text(row["JOB_NAME"])
		run.ID = adapters.RunFromAuto + ":" + run.Job
		r.report.Runs = append(r.report.Runs, run)
	}
	return nil
}

// jobRun reads a finished run of a scheduler job: these are written down when they end.
func jobRun(row map[string]interface{}, message string, code interface{}) adapters.StatisticsRun {
	run := adapters.StatisticsRun{RawStatus: common.Text(row["STATUS"]), Status: oracleStatus(common.Text(row["STATUS"]))}
	if start := utcTime(row["STARTED"]); start != nil {
		run.Start = *start
	}
	if s := common.Whole(row["SECONDS"]); s != nil {
		run.Seconds = float64(*s)
	}
	end := run.Start.Add(time.Duration(run.Seconds) * time.Second)
	run.End = &end
	if run.Status != adapters.RunCompleted {
		run.Error = withoutStack(message)
		if n := common.Whole(code); run.Error == "" && n != nil && *n != 0 {
			run.Error = fmt.Sprintf("ORA-%05d", max(*n, -*n))
		}
	}
	return run
}

// withoutStack leaves out the lines that only say where in PL/SQL an error came by.
func withoutStack(message string) string {
	var kept []string
	for _, line := range strings.Split(message, "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "ORA-06512") {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

type oracleJob struct{ owner, name, action string }

// scheduledJobs reads the runs of the jobs that somebody scheduled to gather statistics.
func (r *statsReading) scheduledJobs(ctx context.Context, since time.Time, extra []string) error {
	rows, ok, err := r.read(ctx, "jobs", true, `
		SELECT j.owner, j.job_name, j.enabled, j.state, j.job_action, p.program_action
		FROM dba_scheduler_jobs j
		LEFT JOIN dba_scheduler_programs p ON p.owner = j.program_owner AND p.program_name = j.program_name
		WHERE `+fmt.Sprintf(userSchemas, "j.owner"))
	if err != nil {
		return err
	}
	var jobs []oracleJob
	if ok && len(rows) > 0 {
		callers, _, err := r.read(ctx, "jobs", true, `
			SELECT DISTINCT d.owner, d.name FROM dba_dependencies d
			WHERE d.referenced_name = 'DBMS_STATS' AND `+fmt.Sprintf(userSchemas, "d.owner"))
		if err != nil {
			return err
		}
		for _, row := range rows {
			action := common.Text(row["JOB_ACTION"])
			if action == "" {
				action = common.Text(row["PROGRAM_ACTION"])
			}
			job := oracleJob{common.Text(row["OWNER"]), common.Text(row["JOB_NAME"]), action}
			if !gathersStatistics(job, callers) {
				continue
			}
			jobs = append(jobs, job)
			if state := common.Text(row["STATE"]); common.Text(row["ENABLED"]) != "TRUE" {
				r.report.Settings = append(r.report.Settings, adapters.StatisticsSetting{Name: "job " + job.owner + "." + job.name, Value: state, Problem: true})
			}
		}
	}

	var where []string
	args := []any{since.UTC().Format(statsTimeFormat)}
	for _, j := range jobs {
		args = append(args, j.owner, j.name)
		where = append(where, fmt.Sprintf("(d.owner = :%d AND d.job_name = :%d)", len(args)-1, len(args)))
		if len(where) == 400 { // Oracle takes a thousand values in one place and nobody has that many
			break
		}
	}
	for _, name := range extra {
		args = append(args, likePattern(name))
		where = append(where, fmt.Sprintf(`d.owner || '.' || d.job_name LIKE :%d ESCAPE '\'`, len(args)))
	}
	if len(where) == 0 {
		return nil
	}
	rows, _, err = r.read(ctx, "jobs", true, `
		SELECT d.log_id, d.owner, d.job_name, d.status, d.error# AS job_error, d.errors, d.additional_info,
		       `+timestampUTC("d.actual_start_date")+` AS started, `+intervalSeconds("d.run_duration")+` AS seconds
		FROM dba_scheduler_job_run_details d
		WHERE SYS_EXTRACT_UTC(d.actual_start_date) >= TO_TIMESTAMP(:1, 'YYYY-MM-DD HH24:MI:SS') AND (`+strings.Join(where, " OR ")+`)
		ORDER BY d.actual_start_date DESC FETCH FIRST `+fmt.Sprint(common.StatsRunLimit+1)+` ROWS ONLY`, args...)
	if err != nil {
		return err
	}
	rows, _ = r.cut(rows, common.StatsRunLimit, "jobs")
	for _, row := range rows {
		message := common.Text(row["ERRORS"])
		if message == "" {
			message = common.Text(row["ADDITIONAL_INFO"])
		}
		run := jobRun(row, message, row["JOB_ERROR"])
		run.Source = adapters.RunFromJob
		run.Name = common.Text(row["OWNER"]) + "." + common.Text(row["JOB_NAME"])
		run.ID = adapters.RunFromJob + ":" + common.Text(row["LOG_ID"])
		r.report.Runs = append(r.report.Runs, run)
	}
	return nil
}

// gathersStatistics looks for DBMS_STATS in what a job runs: directly, or in a procedure or package
// that it calls and that depends on DBMS_STATS.
func gathersStatistics(j oracleJob, callers []map[string]interface{}) bool {
	action := strings.ToUpper(j.action)
	if strings.Contains(action, "DBMS_STATS") {
		return true
	}
	words := strings.FieldsFunc(strings.ReplaceAll(action, `"`, ""), func(c rune) bool {
		return c != '_' && c != '$' && c != '#' && c != '.' && (c < '0' || c > '9') && (c < 'A' || c > 'Z') && c < 128
	})
	for _, c := range callers {
		owner, name := strings.ToUpper(common.Text(c["OWNER"])), strings.ToUpper(common.Text(c["NAME"]))
		for _, w := range words {
			full := owner + "." + name
			if w == full || strings.HasPrefix(w, full+".") {
				return true
			}
			if strings.ToUpper(j.owner) == owner && (w == name || strings.HasPrefix(w, name+".")) {
				return true
			}
		}
	}
	return false
}

// likePattern turns OWNER.STATS_* into a pattern for LIKE.
func likePattern(name string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`, `*`, `%`).Replace(strings.ToUpper(strings.TrimSpace(name)))
}

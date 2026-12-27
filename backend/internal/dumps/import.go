// SPDX-License-Identifier: AGPL-3.0-only

package dumps

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/registry"
	"github.com/networkini/findiff/backend/internal/dumpfmt"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/tabledef"
)

const (
	ModeAppend  = "append"
	ModeReplace = "replace"

	importBatchRows = 500
)

var (
	ErrImportDisabled = errors.New("import is not enabled for this database: configure a write connection first")
	ErrImportBusy     = errors.New("an import into this database is already running")
)

type ImportOptions struct {
	Mode              string   `json:"mode"`
	DryRun            bool     `json:"dry_run"`
	Tables            []string `json:"tables,omitempty"` // dump table names to load; empty = all
	SkipMissingTables bool     `json:"skip_missing_tables"`
	// CreateMissing creates the tables the dump carries a definition for and the
	// target lacks, instead of failing or skipping them. Same engine only.
	CreateMissing bool `json:"create_missing,omitempty"`
}

type ImportRequest struct {
	TargetDatabaseID string
	SourceJobID      string
	Options          ImportOptions
	CreatedBy        string
	ScheduleID       string
}

// StartImport validates synchronously (so the caller can return a precise HTTP
// error) and then queues the work.
func (s *Service) StartImport(ctx context.Context, req ImportRequest) (string, error) {
	if req.Options.Mode != ModeAppend && req.Options.Mode != ModeReplace {
		return "", fmt.Errorf("mode must be %q or %q", ModeAppend, ModeReplace)
	}
	target, err := s.store.GetMonitoredDatabase(ctx, req.TargetDatabaseID)
	if err != nil {
		return "", err
	}
	if target == nil {
		return "", fmt.Errorf("target database %s not found", req.TargetDatabaseID)
	}
	if !registry.CanImport(target.EngineType) {
		return "", fmt.Errorf("importing into %s is not supported yet (export works for every engine)", target.EngineType)
	}
	enc, err := s.store.GetImportConnection(ctx, target.ID)
	if err != nil {
		return "", err
	}
	if enc == "" {
		return "", ErrImportDisabled
	}
	src, err := s.store.GetDumpJob(ctx, req.SourceJobID)
	if err != nil {
		return "", err
	}
	if src == nil || (src.Kind != store.DumpKindExport && src.Kind != store.DumpKindUpload) || src.Status != store.DumpSucceeded || src.FileName == "" {
		return "", errors.New("source must be a finished export or upload that still has its file")
	}
	if _, err := os.Stat(s.filePath(src.FileName)); err != nil {
		return "", errors.New("the dump file is no longer on disk")
	}

	s.mu.Lock()
	if s.importing[target.ID] {
		s.mu.Unlock()
		return "", ErrImportBusy
	}
	// A dry run changes nothing, so it does not hold the lock.
	if !req.Options.DryRun {
		s.importing[target.ID] = true
	}
	s.mu.Unlock()
	release := func() {
		if !req.Options.DryRun {
			s.mu.Lock()
			delete(s.importing, target.ID)
			s.mu.Unlock()
		}
	}

	opts, _ := json.Marshal(req.Options)
	jobID, err := s.store.CreateDumpJob(ctx, store.DumpJob{
		Kind: store.DumpKindImport, DatabaseID: target.ID, DatabaseName: target.Name, EngineType: target.EngineType,
		OptionsJSON: string(opts), SourceJobID: src.ID, CreatedBy: req.CreatedBy, ScheduleID: req.ScheduleID,
	})
	if err != nil {
		release()
		return "", err
	}
	s.run(jobID, func(ctx context.Context, j *jobCtx) error {
		defer release()
		return s.doImport(ctx, j, target, enc, src, req.Options)
	})
	return jobID, nil
}

type planTable struct {
	name    string
	cols    []dumpfmt.Column
	rows    int64
	target  string   // qualified name in the target
	tcols   []string // target column names, in dump column order
	pk      []string
	skip    bool
	skipWhy string
	def     *dumpfmt.Definition // from the dump, nil when it carries none
	table   *tabledef.Table     // def read into data; only this is ever turned into SQL
	create  bool                // the target lacks this table and the import will create it
}

func (s *Service) doImport(ctx context.Context, j *jobCtx, target *store.MonitoredDatabase, encConn string, src *store.DumpJob, opts ImportOptions) error {
	mode := "DRY RUN"
	if !opts.DryRun {
		mode = strings.ToUpper(opts.Mode)
	}
	j.logf("info", "import into %q (%s) from %q — %s", target.Name, target.EngineType, src.DatabaseName, mode)

	// 1. Verify the whole dump before touching the target.
	j.log("info", "verifying dump integrity…")
	plan, header, err := s.readPlan(ctx, src)
	if err != nil {
		return fmt.Errorf("dump verification failed: %w", err)
	}
	var totalRows int64
	for _, p := range plan {
		totalRows += p.rows
	}
	j.logf("info", "dump is intact: %d table(s), %d row(s), exported from %s (%s)", len(plan), totalRows, header.Database, header.Engine)

	// 2. Compare with the target schema.
	connStr, err := s.box.DecryptConnection(encConn)
	if err != nil {
		return fmt.Errorf("reading write connection: %w", err)
	}
	w, err := registry.NewWriter(target.EngineType, connStr)
	if err != nil {
		return err
	}
	defer w.Close()

	meta, err := w.GetMetadata(ctx)
	if err != nil {
		return fmt.Errorf("reading target schema over the write connection: %w", err)
	}
	fks, err := w.GetForeignKeys(ctx)
	if err != nil {
		j.logf("warn", "could not read target foreign keys (%v): load order is not checked", err)
	}

	selected := map[string]bool{}
	for _, t := range opts.Tables {
		selected[t] = true
	}
	problems := matchPlan(plan, meta, selected, opts.SkipMissingTables, opts.CreateMissing)
	var dw adapters.DDLWriter
	if opts.CreateMissing {
		var cp []problem
		dw, cp = planCreations(ctx, w, plan, meta, header.Engine, target.EngineType)
		problems = append(problems, cp...)
	}
	problems = append(problems, checkLoadOrder(plan, fks)...)
	fatal := 0
	load := 0
	for _, p := range plan {
		switch {
		case p.skip:
			j.logf("warn", "%s: skipped (%s)", p.name, p.skipWhy)
		case p.create:
			load++
			j.logf("info", "%s → %s: new table, %d row(s), %d column(s)", p.name, p.target, p.rows, len(p.cols))
		default:
			load++
			j.logf("info", "%s → %s: %d row(s), %d column(s)", p.name, p.target, p.rows, len(p.cols))
		}
	}
	for _, pr := range problems {
		j.log(pr.level, pr.msg)
		if pr.level == "error" {
			fatal++
		}
	}
	j.progress(load, 0, 0, "")

	if fatal > 0 {
		return fmt.Errorf("%d problem(s) found; nothing was changed", fatal)
	}
	if load == 0 {
		return errors.New("no tables to import")
	}
	creating := 0
	for _, p := range plan {
		if p.create && !p.skip {
			creating++
		}
	}
	if opts.DryRun {
		if creating > 0 {
			j.logf("info", "dry run OK: %d table(s) would be loaded (%s), %d of them created first; nothing was changed", load, opts.Mode, creating)
		} else {
			j.logf("info", "dry run OK: %d table(s) would be loaded (%s); nothing was changed", load, opts.Mode)
		}
		return nil
	}

	// Table creation. Where the engine can roll DDL back it runs inside the import
	// transaction, so the all-or-nothing guarantee covers it. Where it cannot
	// (MySQL, MariaDB, Oracle commit DDL implicitly) the tables are created first
	// and dropped again if anything fails afterwards.
	txDDL := dw != nil && dw.TransactionalDDL()
	byDumpName := map[string]*planTable{}
	for _, p := range plan {
		byDumpName[p.name] = p
	}
	resolve := func(dumpName string) (string, bool) {
		if t, ok := byDumpName[dumpName]; ok && !t.skip && t.target != "" {
			return dw.QuoteTable(t.target), true
		}
		return "", false
	}
	var made []string // quoted names created outside the transaction
	committed := false
	defer func() {
		if committed || len(made) == 0 {
			return
		}
		for i := len(made) - 1; i >= 0; i-- {
			if err := dw.ExecDDL(context.Background(), "DROP TABLE "+made[i]); err != nil {
				j.logf("warn", "could not drop %s again after the failed import: %v", made[i], err)
			} else {
				j.logf("info", "dropped %s again, because the import failed", made[i])
			}
		}
	}()
	if creating > 0 && !txDDL {
		for _, p := range plan {
			if !p.create || p.skip {
				continue
			}
			stmt := p.table.Create(dw.QuoteTable(p.target), resolve)
			if err := dw.ExecDDL(ctx, stmt); err != nil {
				return fmt.Errorf("creating %s: %w", p.target, err)
			}
			made = append(made, dw.QuoteTable(p.target))
			j.logf("info", "%s: created (this engine commits it immediately)", p.target)
		}
	}

	// 3. Load in a single transaction: any failure rolls everything back.
	j.logf("info", "starting load (%s) in one transaction", opts.Mode)
	tx, err := w.BeginTx(ctx)
	if err != nil {
		return err
	}
	txDone := false
	defer func() {
		if !txDone {
			_ = tx.Rollback()
		}
	}()

	if creating > 0 && txDDL {
		for _, p := range plan {
			if !p.create || p.skip {
				continue
			}
			stmt := p.table.Create(dw.QuoteTable(p.target), resolve)
			if err := tx.ExecDDL(ctx, stmt); err != nil {
				return fmt.Errorf("creating %s: %w", p.target, err)
			}
			j.logf("info", "%s: created (inside the transaction)", p.target)
		}
	}

	if opts.Mode == ModeReplace {
		// Children before parents so foreign keys do not block the deletes.
		for i := len(plan) - 1; i >= 0; i-- {
			p := plan[i]
			if p.skip || p.create { // a table created a moment ago is empty
				continue
			}
			if err := tx.ClearTable(ctx, p.target); err != nil {
				return err
			}
			j.logf("info", "%s: cleared", p.target)
		}
	}

	if err := s.loadStream(ctx, j, tx, src, plan, load); err != nil {
		return err
	}

	// Indexes and foreign keys of created tables go on after the data, which is faster
	// and means a foreign key is checked against the finished load.
	var after []string
	for _, p := range plan {
		if !p.create || p.skip || p.table == nil {
			continue
		}
		for _, st := range p.table.After(dw.QuoteTable(p.target), resolve) {
			if st.Missing != "" {
				j.logf("warn", "%s: skipped a constraint that refers to %s, which is not part of this import", p.target, st.Missing)
				continue
			}
			after = append(after, st.SQL)
		}
	}
	if txDDL {
		for _, stmt := range after {
			if err := tx.ExecDDL(ctx, stmt); err != nil {
				return fmt.Errorf("adding an index or constraint: %w", err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing: %w", err)
	}
	txDone, committed = true, true
	j.logf("info", "import complete: %d table(s) loaded and committed", load)
	if !txDDL {
		// The data is committed: an index that cannot be built is reported, not undone.
		for _, stmt := range after {
			if err := dw.ExecDDL(ctx, stmt); err != nil {
				j.logf("warn", "could not add an index or constraint (the data is loaded): %v", err)
			}
		}
	}
	if len(after) > 0 {
		j.logf("info", "%d index(es) and constraint(s) added to the new table(s)", len(after))
	}
	if target.EngineType == "oracle" {
		// Advancing them needs DDL, which Oracle commits implicitly and would break the all-or-nothing guarantee.
		j.log("warn", "Oracle identity columns and sequences were not advanced past the loaded keys; if new rows are generated by them, move them forward before inserting")
	}
	j.log("warn", "if this database is monitored, the next snapshot will report these changes as differences")
	return nil
}

// openPlain opens a stored dump and decrypts it.
func (s *Service) openPlain(src *store.DumpJob) (io.ReadCloser, io.Reader, error) {
	f, err := os.Open(s.filePath(src.FileName))
	if err != nil {
		return nil, nil, fmt.Errorf("opening dump file: %w", err)
	}
	r, err := s.box.DecryptReader(bufio.NewReaderSize(f, 256*1024))
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, r, nil
}

// OpenDownload returns the decrypted dump stream for download or sharing.
func (s *Service) OpenDownload(ctx context.Context, jobID string) (io.ReadCloser, *store.DumpJob, error) {
	job, err := s.store.GetDumpJob(ctx, jobID)
	if err != nil {
		return nil, nil, err
	}
	if job == nil || job.FileName == "" || job.Status != store.DumpSucceeded {
		return nil, nil, errors.New("no downloadable dump for this job")
	}
	f, r, err := s.openPlain(job)
	if err != nil {
		return nil, nil, err
	}
	return struct {
		io.Reader
		io.Closer
	}{r, f}, job, nil
}

// readPlan streams the dump once, validating it end to end and collecting its table list.
func (s *Service) readPlan(ctx context.Context, src *store.DumpJob) ([]*planTable, dumpfmt.Header, error) {
	f, r, err := s.openPlain(src)
	if err != nil {
		return nil, dumpfmt.Header{}, err
	}
	defer f.Close()
	rd, err := dumpfmt.NewReader(r)
	if err != nil {
		return nil, dumpfmt.Header{}, err
	}
	var plan []*planTable
	var cur *planTable
	for {
		if err := ctx.Err(); err != nil {
			return nil, dumpfmt.Header{}, err
		}
		it, err := rd.Next()
		if err == io.EOF {
			return plan, rd.Header(), nil
		}
		if err != nil {
			return nil, dumpfmt.Header{}, err
		}
		switch it.Kind {
		case dumpfmt.ItemTable:
			cur = &planTable{name: it.Table, cols: it.Columns, def: it.Def}
			plan = append(plan, cur)
		case dumpfmt.ItemEnd:
			cur.rows = it.Rows
		}
	}
}

type problem struct{ level, msg string }

// matchPlan resolves every dump table to a target table and column set,
// marking tables to skip and returning problems (level "error" blocks the import).
func matchPlan(plan []*planTable, meta []adapters.TableMetadata, selected map[string]bool, skipMissing, createMissing bool) []problem {
	var out []problem
	byQN := map[string]adapters.TableMetadata{}
	byBase := map[string][]adapters.TableMetadata{}
	for _, t := range meta {
		byQN[t.QualifiedName()] = t
		k := strings.ToLower(t.TableName)
		byBase[k] = append(byBase[k], t)
	}
	for _, p := range plan {
		if len(selected) > 0 && !selected[p.name] {
			p.skip, p.skipWhy = true, "not selected"
			continue
		}
		var t adapters.TableMetadata
		var found bool
		if m, ok := byQN[p.name]; ok {
			t, found = m, true
		} else {
			base := p.name
			if i := strings.LastIndex(base, "."); i >= 0 {
				base = base[i+1:]
			}
			cands := byBase[strings.ToLower(base)]
			switch len(cands) {
			case 1:
				t, found = cands[0], true
			case 0:
			default:
				out = append(out, problem{"error", fmt.Sprintf("%s: ambiguous — matches %d tables in the target", p.name, len(cands))})
				p.skip, p.skipWhy = true, "ambiguous"
				continue
			}
		}
		if !found && createMissing {
			if p.def == nil {
				out = append(out, problem{"error", fmt.Sprintf("%s: no such table in the target, and the dump has no definition for it (export it again with this version)", p.name)})
				p.skip, p.skipWhy = true, "no definition"
				continue
			}
			p.create = true // the target name is decided by the writer, see planCreations
			continue
		}
		if !found {
			if skipMissing {
				p.skip, p.skipWhy = true, "no such table in the target"
				out = append(out, problem{"warn", fmt.Sprintf("%s: no such table in the target; skipped", p.name)})
			} else {
				p.skip, p.skipWhy = true, "no such table in the target"
				out = append(out, problem{"error", fmt.Sprintf("%s: no such table in the target (import loads into existing tables; create the schema first)", p.name)})
			}
			continue
		}
		p.target = t.QualifiedName()
		tcols := map[string]string{}
		for _, c := range t.Columns {
			tcols[strings.ToLower(c.ColumnName)] = c.ColumnName
			if c.IsPrimaryKey {
				p.pk = append(p.pk, c.ColumnName)
			}
		}
		used := map[string]bool{}
		for _, c := range p.cols {
			name, ok := tcols[strings.ToLower(c.Name)]
			if !ok {
				out = append(out, problem{"error", fmt.Sprintf("%s: column %q does not exist in target table %s", p.name, c.Name, p.target)})
				continue
			}
			p.tcols = append(p.tcols, name)
			used[strings.ToLower(c.Name)] = true
		}
		for lc, name := range tcols {
			if !used[lc] {
				out = append(out, problem{"warn", fmt.Sprintf("%s: target column %q is not in the dump and will get its default/NULL", p.target, name)})
			}
		}
	}
	// Two dump tables must never resolve to the same target: the second load
	// would collide with (or, on replace, silently overwrite) the first. This
	// happens when a dump spans several source schemas that share table names.
	firstFor := map[string]string{}
	for _, p := range plan {
		if p.skip || p.target == "" {
			continue
		}
		if first, dup := firstFor[p.target]; dup {
			out = append(out, problem{"error", fmt.Sprintf("%s and %s would both be loaded into %s; export a single schema, or select the tables to import", first, p.name, p.target)})
			continue
		}
		firstFor[p.target] = p.name
	}
	return out
}

// checkLoadOrder warns when a table is loaded before a table it references.
func checkLoadOrder(plan []*planTable, fks []adapters.ForeignKey) []problem {
	pos := map[string]int{}
	for i, p := range plan {
		if !p.skip {
			pos[p.target] = i
		}
	}
	var out []problem
	seen := map[string]bool{}
	for _, fk := range fks {
		c, okC := pos[fk.FromTable]
		p, okP := pos[fk.ToTable]
		if okC && okP && fk.FromTable != fk.ToTable && c < p {
			key := fk.FromTable + ">" + fk.ToTable
			if !seen[key] {
				seen[key] = true
				out = append(out, problem{"warn", fmt.Sprintf("order: %s is loaded before %s, which it references; the load may fail on foreign-key checks", fk.FromTable, fk.ToTable)})
			}
		}
	}
	return out
}

func (s *Service) loadStream(ctx context.Context, j *jobCtx, tx adapters.TxWriter, src *store.DumpJob, plan []*planTable, load int) error {
	f, r, err := s.openPlain(src)
	if err != nil {
		return err
	}
	defer f.Close()
	rd, err := dumpfmt.NewReader(r)
	if err != nil {
		return err
	}
	byName := map[string]*planTable{}
	for _, p := range plan {
		byName[p.name] = p
	}

	var cur *planTable
	var batch [][]any
	var rows int64
	done := 0

	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if err := tx.InsertRows(ctx, cur.target, cur.tcols, batch); err != nil {
			return err
		}
		batch = batch[:0]
		return nil
	}

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		it, err := rd.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch it.Kind {
		case dumpfmt.ItemTable:
			cur = byName[it.Table]
		case dumpfmt.ItemRow:
			if cur == nil || cur.skip {
				continue
			}
			batch = append(batch, it.Values)
			rows++
			if len(batch) >= importBatchRows {
				if err := flush(); err != nil {
					return err
				}
				j.progress(load, done, rows, cur.target)
			}
		case dumpfmt.ItemEnd:
			if cur == nil || cur.skip {
				continue
			}
			if err := flush(); err != nil {
				return err
			}
			if err := tx.AfterLoad(ctx, cur.target, cur.pk); err != nil {
				return err
			}
			done++
			j.logf("info", "%s: %d row(s) loaded", cur.target, cur.rows)
			j.progress(load, done, rows, cur.target)
			cur = nil
		}
	}
}

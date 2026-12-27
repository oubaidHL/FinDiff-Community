// SPDX-License-Identifier: AGPL-3.0-only

package dumps

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/dumpfmt"
	"github.com/networkini/findiff/backend/internal/store"
)

const exportPageSize = 2000

type ExportOptions struct {
	Tables []string `json:"tables,omitempty"` // qualified names; empty = every table
	// Anonymize hides personal data in the dump itself: the original values never reach the file.
	Anonymize *AnonymizeOptions `json:"anonymize,omitempty"`
	// Destinations are the ids of saved remote destinations the finished dump is copied to.
	Destinations []string `json:"destinations,omitempty"`
}

type ExportRequest struct {
	DatabaseID string
	Options    ExportOptions
	CreatedBy  string
	ScheduleID string
}

// StartExport queues an export and returns its job id immediately.
func (s *Service) StartExport(ctx context.Context, req ExportRequest) (string, error) {
	db, err := s.store.GetMonitoredDatabase(ctx, req.DatabaseID)
	if err != nil {
		return "", err
	}
	if db == nil {
		return "", fmt.Errorf("monitored database %s not found", req.DatabaseID)
	}
	if req.Options.Anonymize != nil {
		// Fail now, in the caller's request, not later in a background job nobody is watching.
		if _, _, err := s.resolveAnonymize(ctx, req.Options.Anonymize); err != nil {
			return "", err
		}
	}
	if err := s.checkDestinations(ctx, req.Options.Destinations); err != nil {
		return "", err
	}
	opts, _ := json.Marshal(req.Options)
	jobID, err := s.store.CreateDumpJob(ctx, store.DumpJob{
		Kind: store.DumpKindExport, DatabaseID: db.ID, DatabaseName: db.Name, EngineType: db.EngineType,
		OptionsJSON: string(opts), CreatedBy: req.CreatedBy, ScheduleID: req.ScheduleID,
	})
	if err != nil {
		return "", err
	}
	s.run(jobID, func(ctx context.Context, j *jobCtx) error { return s.doExport(ctx, j, jobID, db, req.Options) })
	return jobID, nil
}

func (s *Service) doExport(ctx context.Context, j *jobCtx, jobID string, db *store.MonitoredDatabase, opts ExportOptions) error {
	j.logf("info", "export of %q (%s) started", db.Name, db.EngineType)
	adapter, _, err := s.openSource(ctx, db.ID)
	if err != nil {
		return err
	}
	defer adapter.Close()

	meta, err := adapter.GetMetadata(ctx)
	if err != nil {
		return fmt.Errorf("reading schema: %w", err)
	}
	fks, err := adapter.GetForeignKeys(ctx)
	if err != nil {
		// Ordering is a convenience for import; a dump without it is still valid.
		j.logf("warn", "could not read foreign keys (%v): tables will be in alphabetical order", err)
	}

	tables, err := selectTables(meta, opts.Tables)
	if err != nil {
		return err
	}
	tables = orderParentsFirst(tables, fks)
	if len(tables) == 0 {
		return fmt.Errorf("nothing to export: the database has no tables")
	}
	j.progress(len(tables), 0, 0, "")
	j.logf("info", "%d table(s) to export", len(tables))

	name := fmt.Sprintf("%s.fdump", jobID)
	partPath := s.filePath(name) + ".part"
	f, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("creating dump file: %w", err)
	}
	// Any early return leaves no half-written (and possibly sensitive) file behind.
	committed := false
	defer func() {
		f.Close()
		if !committed {
			_ = os.Remove(partPath)
		}
	}()

	var anon *Anonymizer
	hdr := dumpfmt.Header{Engine: db.EngineType, Database: db.Name}
	if opts.Anonymize != nil {
		rules, tplName, err := s.resolveAnonymize(ctx, opts.Anonymize)
		if err != nil {
			return err
		}
		salt := make([]byte, 32)
		if _, err := randRead(salt); err != nil {
			return err
		}
		if anon, err = NewAnonymizer(rules, salt); err != nil {
			return err
		}
		hdr.Anonymized, hdr.Template = true, tplName
		j.logf("info", "anonymisation on (%d rule(s)%s): matching columns are replaced before they are written", len(rules), withTemplate(tplName))
	}

	bw := bufio.NewWriterSize(f, 256*1024)
	enc, err := s.box.EncryptWriter(bw)
	if err != nil {
		return err
	}
	w, err := dumpfmt.NewWriter(enc, hdr)
	if err != nil {
		return err
	}

	var rows int64
	for i, t := range tables {
		if err := ctx.Err(); err != nil {
			return err
		}
		qn := t.QualifiedName()
		n, err := s.exportTable(ctx, j, adapter, w, anon, t, &rows, i, len(tables))
		if err != nil {
			return fmt.Errorf("exporting %s: %w", qn, err)
		}
		j.logf("info", "%s: %d row(s)", qn, n)
		j.progress(len(tables), i+1, rows, qn)
	}

	if err := w.Close(); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	if err := bw.Flush(); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	st, _ := f.Stat()
	if err := os.Rename(partPath, s.filePath(name)); err != nil {
		return err
	}
	committed = true
	j.onFile(name, st.Size())
	j.logf("info", "export complete: %d table(s), %d row(s), %d bytes (encrypted at rest)", len(tables), rows, st.Size())
	if len(opts.Destinations) > 0 {
		// The dump exists and is kept locally; a failed copy is reported but does not undo it.
		if err := s.sendFile(ctx, j, name, db.Name, time.Now(), opts.Anonymize != nil, opts.Destinations); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			j.logf("warn", "the dump was created but %v", err)
		}
	}
	return nil
}

func (s *Service) exportTable(ctx context.Context, j *jobCtx, a adapters.DBAdapter, w *dumpfmt.Writer, anon *Anonymizer, t adapters.TableMetadata, totalRows *int64, idx, total int) (int64, error) {
	cols := make([]dumpfmt.Column, len(t.Columns))
	var pk []string
	for i, c := range t.Columns {
		cols[i] = dumpfmt.Column{Name: c.ColumnName, Type: c.DataType, PK: c.IsPrimaryKey}
		if c.IsPrimaryKey {
			pk = append(pk, c.ColumnName)
		}
	}
	qn := t.QualifiedName()
	var def *dumpfmt.Definition
	if d, ok := a.(adapters.TableDefiner); ok {
		if td, err := d.TableDefinition(ctx, qn); err != nil {
			j.logf("warn", "%s: its definition could not be read, so this dump cannot create it on import (%v)", qn, err)
		} else if td != nil {
			def = &dumpfmt.Definition{Create: td.Create, After: td.After}
		}
	}
	if err := w.BeginTableDef(qn, cols, def); err != nil {
		return 0, err
	}

	var ta *TableAnon
	if anon != nil {
		var err error
		if ta, err = anon.ForTable(qn, cols); err != nil {
			return 0, err
		}
		var hidden []string
		for _, p := range ta.Plan {
			if p.Action != ActionKeep {
				hidden = append(hidden, p.Name+"→"+p.Action)
			}
		}
		if len(hidden) > 0 {
			j.logf("info", "%s: anonymised columns: %s", qn, strings.Join(hidden, ", "))
		} else {
			j.logf("warn", "%s: no anonymisation rule matches any column, so this table is exported as it is", qn)
		}
	}

	emit := func(page []map[string]interface{}) error {
		for _, row := range page {
			vals := make([]any, len(cols))
			for i, c := range cols {
				vals[i] = lookup(row, c.Name)
			}
			if ta != nil {
				ta.Apply(vals)
			}
			if err := w.WriteRow(vals); err != nil {
				return err
			}
		}
		*totalRows += int64(len(page))
		j.progress(total, idx, *totalRows, qn)
		return nil
	}

	if len(pk) == 0 {
		// Keyset paging needs a key; without one the whole table is read at once.
		j.logf("warn", "%s has no primary key: reading it in one pass (memory grows with table size)", qn)
		page, err := a.FetchTableRows(ctx, qn)
		if err != nil {
			return 0, err
		}
		if err := emit(page); err != nil {
			return 0, err
		}
	} else if err := readWhole(ctx, j, a, qn, pk, emit); err != nil {
		return 0, err
	}
	return w.EndTable()
}

// lookup finds a column in a row map, tolerating case differences (Oracle upper-cases).
func lookup(row map[string]interface{}, col string) any {
	if v, ok := row[col]; ok {
		return v
	}
	for k, v := range row {
		if strings.EqualFold(k, col) {
			return v
		}
	}
	return nil
}

func selectTables(meta []adapters.TableMetadata, wanted []string) ([]adapters.TableMetadata, error) {
	if len(wanted) == 0 {
		out := append([]adapters.TableMetadata(nil), meta...)
		sort.SliceStable(out, func(i, j int) bool { return out[i].QualifiedName() < out[j].QualifiedName() })
		return out, nil
	}
	byName := map[string]adapters.TableMetadata{}
	for _, t := range meta {
		byName[t.QualifiedName()] = t
	}
	var out []adapters.TableMetadata
	var missing []string
	seen := map[string]bool{}
	for _, n := range wanted {
		if seen[n] {
			continue
		}
		seen[n] = true
		if t, ok := byName[n]; ok {
			out = append(out, t)
		} else {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("table(s) not found in the database: %s", strings.Join(missing, ", "))
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].QualifiedName() < out[j].QualifiedName() })
	return out, nil
}

// orderParentsFirst sorts tables so a table comes after every table it
// references (restricted to the selected set), which is the order an import
// needs to satisfy foreign keys. Ties keep alphabetical order, and a cycle does
// not fail: its members are appended in alphabetical order after the rest.
func orderParentsFirst(tables []adapters.TableMetadata, fks []adapters.ForeignKey) []adapters.TableMetadata {
	in := map[string]adapters.TableMetadata{}
	for _, t := range tables {
		in[t.QualifiedName()] = t
	}
	deps := map[string]map[string]bool{} // child -> parents
	for _, fk := range fks {
		if fk.FromTable == fk.ToTable {
			continue
		}
		_, okC := in[fk.FromTable]
		_, okP := in[fk.ToTable]
		if okC && okP {
			if deps[fk.FromTable] == nil {
				deps[fk.FromTable] = map[string]bool{}
			}
			deps[fk.FromTable][fk.ToTable] = true
		}
	}
	names := make([]string, 0, len(tables))
	for _, t := range tables {
		names = append(names, t.QualifiedName())
	}
	sort.Strings(names)

	var out []adapters.TableMetadata
	placed := map[string]bool{}
	for len(out) < len(tables) {
		progress := false
		for _, n := range names {
			if placed[n] {
				continue
			}
			ready := true
			for p := range deps[n] {
				if !placed[p] {
					ready = false
					break
				}
			}
			if ready {
				out = append(out, in[n])
				placed[n] = true
				progress = true
			}
		}
		if !progress { // cycle
			for _, n := range names {
				if !placed[n] {
					out = append(out, in[n])
					placed[n] = true
				}
			}
		}
	}
	return out
}

func withTemplate(name string) string {
	if name == "" {
		return ""
	}
	return ", template " + strconv.Quote(name)
}

// resolveAnonymize turns the request into the rules to apply: inline rules first (they override),
// then the template's. It returns the template's name for the dump header.
func (s *Service) resolveAnonymize(ctx context.Context, o *AnonymizeOptions) ([]Rule, string, error) {
	rules := append([]Rule(nil), o.Rules...)
	name := ""
	if o.TemplateID != "" {
		if tr, n, ok := builtinRules(o.TemplateID); ok {
			rules, name = append(rules, tr...), n
		} else {
			t, err := s.store.GetAnonTemplate(ctx, o.TemplateID)
			if err != nil {
				return nil, "", err
			}
			if t == nil {
				return nil, "", fmt.Errorf("anonymisation template %s not found", o.TemplateID)
			}
			var tr []Rule
			if err := json.Unmarshal([]byte(t.RulesJSON), &tr); err != nil {
				return nil, "", fmt.Errorf("template %q is damaged: %w", t.Name, err)
			}
			rules, name = append(rules, tr...), t.Name
		}
	}
	if len(rules) == 0 {
		return nil, "", fmt.Errorf("anonymisation is on but there is no rule: pick a template or add a rule")
	}
	if err := ValidateRules(rules); err != nil {
		return nil, "", err
	}
	return rules, name, nil
}

func randRead(b []byte) (int, error) { return rand.Read(b) }

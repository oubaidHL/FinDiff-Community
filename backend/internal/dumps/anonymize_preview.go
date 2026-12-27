// SPDX-License-Identifier: AGPL-3.0-only

package dumps

import (
	"context"
	"fmt"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/dumpfmt"
)

const previewRows = 5

type TablePlan struct {
	Table   string       `json:"table"`
	Columns []ColumnPlan `json:"columns"`
	Error   string       `json:"error,omitempty"`
}

type Preview struct {
	Table   string       `json:"table"`
	Columns []ColumnPlan `json:"columns"`
	Before  [][]any      `json:"before"`
	After   [][]any      `json:"after"`
	Note    string       `json:"note,omitempty"`
}

func columnsOf(t adapters.TableMetadata) []dumpfmt.Column {
	cols := make([]dumpfmt.Column, len(t.Columns))
	for i, c := range t.Columns {
		cols[i] = dumpfmt.Column{Name: c.ColumnName, Type: c.DataType, PK: c.IsPrimaryKey}
	}
	return cols
}

// PlanAnonymize says, per table, which action each column would get. It reads only the schema.
func (s *Service) PlanAnonymize(ctx context.Context, databaseID string, tables []string, o *AnonymizeOptions) ([]TablePlan, error) {
	rules, _, err := s.resolveAnonymize(ctx, o)
	if err != nil {
		return nil, err
	}
	a, err := NewAnonymizer(rules, make([]byte, 32))
	if err != nil {
		return nil, err
	}
	ad, _, err := s.openSource(ctx, databaseID)
	if err != nil {
		return nil, err
	}
	defer ad.Close()
	meta, err := ad.GetMetadata(ctx)
	if err != nil {
		return nil, err
	}
	sel, err := selectTables(meta, tables)
	if err != nil {
		return nil, err
	}
	out := make([]TablePlan, 0, len(sel))
	for _, t := range sel {
		tp := TablePlan{Table: t.QualifiedName()}
		ta, err := a.ForTable(tp.Table, columnsOf(t))
		if err != nil {
			tp.Error = err.Error()
			tp.Columns = []ColumnPlan{}
		} else {
			tp.Columns = ta.Plan
		}
		out = append(out, tp)
	}
	return out, nil
}

// PreviewAnonymize shows the first rows of one table before and after the rules, so a person
// can check a template on real data before any dump exists. It uses a throwaway salt.
func (s *Service) PreviewAnonymize(ctx context.Context, databaseID, table string, o *AnonymizeOptions) (*Preview, error) {
	rules, _, err := s.resolveAnonymize(ctx, o)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 32)
	if _, err := randRead(salt); err != nil {
		return nil, err
	}
	a, err := NewAnonymizer(rules, salt)
	if err != nil {
		return nil, err
	}
	ad, _, err := s.openSource(ctx, databaseID)
	if err != nil {
		return nil, err
	}
	defer ad.Close()
	meta, err := ad.GetMetadata(ctx)
	if err != nil {
		return nil, err
	}
	sel, err := selectTables(meta, []string{table})
	if err != nil {
		return nil, err
	}
	t := sel[0]
	cols := columnsOf(t)
	ta, err := a.ForTable(t.QualifiedName(), cols)
	if err != nil {
		return nil, err
	}
	p := &Preview{Table: t.QualifiedName(), Columns: ta.Plan, Before: [][]any{}, After: [][]any{}}
	var pk []string
	for _, c := range cols {
		if c.PK {
			pk = append(pk, c.Name)
		}
	}
	if len(pk) == 0 {
		// Without a key the only read is the whole table, which a preview must not do.
		p.Note = "This table has no primary key, so no sample rows are shown. The rules still apply on export."
		return p, nil
	}
	page, err := ad.FetchTableRowsPage(ctx, t.QualifiedName(), pk, nil, previewRows)
	if err != nil {
		return nil, fmt.Errorf("reading sample rows: %w", err)
	}
	for _, row := range page {
		before := make([]any, len(cols))
		for i, c := range cols {
			before[i] = jsonSafe(lookup(row, c.Name))
		}
		after := append([]any(nil), before...)
		raw := make([]any, len(cols))
		for i, c := range cols {
			raw[i] = lookup(row, c.Name)
		}
		ta.Apply(raw)
		for i := range raw {
			after[i] = jsonSafe(raw[i])
		}
		p.Before, p.After = append(p.Before, before), append(p.After, after)
	}
	return p, nil
}

// jsonSafe makes binary values printable and keeps long ones short.
func jsonSafe(v any) any {
	switch x := v.(type) {
	case []byte:
		return fmt.Sprintf("<%d bytes>", len(x))
	case string:
		if len(x) > 200 {
			return x[:200] + "…"
		}
	}
	return v
}

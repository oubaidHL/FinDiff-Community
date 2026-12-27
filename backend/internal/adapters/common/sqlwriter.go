// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/networkini/findiff/backend/internal/adapters"
)

// Dialect captures the few things that differ between engines for plain
// INSERT/DELETE. Everything else about writing is shared.
type Dialect struct {
	Quote       func(string) string
	Placeholder func(argIndex int) string // 1-based
	MaxParams   int                       // bind-parameter limit per statement
	AfterLoad   func(ctx context.Context, tx *sql.Tx, quotedTable string, pkColumns []string, quote func(string) string) error

	// BuildInsert renders one INSERT for nRows rows; nil means the standard
	// multi-row "INSERT ... VALUES (...), (...)" (Oracle has no such form).
	BuildInsert func(quotedTable string, quotedCols []string, nRows int, placeholder func(int) string) string
	// BeforeLoad runs once, before the first insert into a table. It may return a
	// cleanup to run after that table is loaded (SQL Server: IDENTITY_INSERT OFF).
	BeforeLoad func(ctx context.Context, tx *sql.Tx, quotedTable string, columns []string) (cleanup func(context.Context) error, err error)
	// ConvertArg adapts a decoded dump value to what the engine's driver accepts.
	ConvertArg func(v any) any
}

const maxRowsPerInsert = 500

type sqlTx struct {
	tx       *sql.Tx
	d        Dialect
	begun    map[string]bool
	cleanups map[string]func(context.Context) error
}

// BeginSQLTx starts a transaction-scoped writer over db.
func BeginSQLTx(ctx context.Context, db *sql.DB, d Dialect) (adapters.TxWriter, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("starting write transaction: %w", err)
	}
	return &sqlTx{tx: tx, d: d, begun: map[string]bool{}, cleanups: map[string]func(context.Context) error{}}, nil
}

func (t *sqlTx) ClearTable(ctx context.Context, table string) error {
	if _, err := t.tx.ExecContext(ctx, "DELETE FROM "+t.d.Quote(table)); err != nil {
		return fmt.Errorf("clearing %s: %w", table, err)
	}
	return nil
}

func (t *sqlTx) InsertRows(ctx context.Context, table string, columns []string, rows [][]any) error {
	if len(rows) == 0 {
		return nil
	}
	if len(columns) == 0 {
		return fmt.Errorf("inserting into %s: no columns", table)
	}
	quotedCols := make([]string, len(columns))
	for i, c := range columns {
		quotedCols[i] = t.d.Quote(c)
	}
	qt := t.d.Quote(table)
	if !t.begun[table] {
		t.begun[table] = true
		if t.d.BeforeLoad != nil {
			cleanup, err := t.d.BeforeLoad(ctx, t.tx, qt, columns)
			if err != nil {
				return fmt.Errorf("preparing %s for load: %w", table, err)
			}
			if cleanup != nil {
				t.cleanups[table] = cleanup
			}
		}
	}
	perStmt := maxRowsPerInsert
	if t.d.MaxParams > 0 && t.d.MaxParams/len(columns) < perStmt {
		perStmt = t.d.MaxParams / len(columns)
	}
	if perStmt < 1 {
		perStmt = 1
	}

	for start := 0; start < len(rows); start += perStmt {
		end := start + perStmt
		if end > len(rows) {
			end = len(rows)
		}
		batch := rows[start:end]

		args := make([]any, 0, len(batch)*len(columns))
		for _, row := range batch {
			if len(row) != len(columns) {
				return fmt.Errorf("inserting into %s: row has %d values for %d columns", table, len(row), len(columns))
			}
			for _, v := range row {
				if t.d.ConvertArg != nil {
					v = t.d.ConvertArg(v)
				}
				args = append(args, v)
			}
		}
		var stmt string
		if t.d.BuildInsert != nil {
			stmt = t.d.BuildInsert(qt, quotedCols, len(batch), t.d.Placeholder)
		} else {
			stmt = buildValuesInsert(qt, quotedCols, len(batch), t.d.Placeholder)
		}
		if _, err := t.tx.ExecContext(ctx, stmt, args...); err != nil {
			return fmt.Errorf("inserting into %s (rows %d-%d of this batch set): %w", table, start+1, end, err)
		}
	}
	return nil
}

func (t *sqlTx) AfterLoad(ctx context.Context, table string, pkColumns []string) error {
	if cleanup := t.cleanups[table]; cleanup != nil {
		delete(t.cleanups, table)
		if err := cleanup(ctx); err != nil {
			return fmt.Errorf("finishing load of %s: %w", table, err)
		}
	}
	if t.d.AfterLoad == nil {
		return nil
	}
	return t.d.AfterLoad(ctx, t.tx, t.d.Quote(table), pkColumns, t.d.Quote)
}

func (t *sqlTx) ExecDDL(ctx context.Context, stmt string) error {
	if _, err := t.tx.ExecContext(ctx, stmt); err != nil {
		return fmt.Errorf("running definition: %w", err)
	}
	return nil
}

func (t *sqlTx) Commit() error   { return t.tx.Commit() }
func (t *sqlTx) Rollback() error { return t.tx.Rollback() }

func buildValuesInsert(quotedTable string, quotedCols []string, nRows int, placeholder func(int) string) string {
	var sb strings.Builder
	sb.WriteString("INSERT INTO " + quotedTable + " (" + strings.Join(quotedCols, ", ") + ") VALUES ")
	n := 0
	for r := 0; r < nRows; r++ {
		if r > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString("(")
		for c := range quotedCols {
			if c > 0 {
				sb.WriteString(", ")
			}
			n++
			sb.WriteString(placeholder(n))
		}
		sb.WriteString(")")
	}
	return sb.String()
}

// BuildInsertAll renders Oracle's multi-row form:
// INSERT ALL INTO t (c) VALUES (:1) INTO t (c) VALUES (:2) SELECT 1 FROM DUAL.
func BuildInsertAll(quotedTable string, quotedCols []string, nRows int, placeholder func(int) string) string {
	var sb strings.Builder
	sb.WriteString("INSERT ALL")
	n := 0
	for r := 0; r < nRows; r++ {
		sb.WriteString(" INTO " + quotedTable + " (" + strings.Join(quotedCols, ", ") + ") VALUES (")
		for c := range quotedCols {
			if c > 0 {
				sb.WriteString(", ")
			}
			n++
			sb.WriteString(placeholder(n))
		}
		sb.WriteString(")")
	}
	sb.WriteString(" SELECT 1 FROM DUAL")
	return sb.String()
}

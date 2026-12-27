// SPDX-License-Identifier: AGPL-3.0-only

package sqlite

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
)

// TableDefinition returns the CREATE TABLE text SQLite itself keeps (so columns,
// defaults, keys, checks and inline foreign keys are exactly the source's), plus
// its explicit indexes. Automatic indexes have no stored SQL and come back with
// the PRIMARY KEY / UNIQUE clauses of the table.
func (a *Adapter) TableDefinition(ctx context.Context, name string) (*adapters.TableDef, error) {
	var create sql.NullString
	if err := a.db.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&create); err != nil {
		return nil, fmt.Errorf("reading the definition of %s: %w", name, err)
	}
	tok, ok := common.TokenizeCreateTable(create.String)
	if !ok {
		return nil, fmt.Errorf("the definition of %s is not a plain CREATE TABLE", name)
	}
	def := &adapters.TableDef{Create: tok}

	rows, err := a.db.QueryContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'index' AND tbl_name = ? AND sql IS NOT NULL ORDER BY name`, name)
	if err != nil {
		return nil, fmt.Errorf("reading the indexes of %s: %w", name, err)
	}
	defer rows.Close()
	for rows.Next() {
		var ix string
		if err := rows.Scan(&ix); err != nil {
			return nil, err
		}
		if t, ok := common.TokenizeIndexTable(ix); ok {
			def.After = append(def.After, t)
		}
	}
	return def, rows.Err()
}

func (w *Writer) TransactionalDDL() bool { return true }

func (w *Writer) NewTableName(_ context.Context, dumpName string) (string, error) {
	return dumpName, nil
}

func (w *Writer) QuoteTable(name string) string { return quoteIdent(name) }

func (w *Writer) ExecDDL(ctx context.Context, stmt string) error {
	if _, err := w.db.ExecContext(ctx, stmt); err != nil {
		return fmt.Errorf("running definition: %w", err)
	}
	return nil
}

var (
	_ adapters.TableDefiner = (*Adapter)(nil)
	_ adapters.DDLWriter    = (*Writer)(nil)
)

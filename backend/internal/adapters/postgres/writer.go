// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
)

// Writer is the write-capable counterpart of Adapter, used only by dump import.
type Writer struct{ *Adapter }

func NewWriter(connStr string) (*Writer, error) {
	a, err := New(connStr)
	if err != nil {
		return nil, err
	}
	return &Writer{a}, nil
}

func (w *Writer) BeginTx(ctx context.Context) (adapters.TxWriter, error) {
	return common.BeginSQLTx(ctx, w.db, common.Dialect{
		Quote:       quoteIdent,
		Placeholder: placeholder,
		MaxParams:   60000, // protocol limit is 65535
		AfterLoad:   advanceSerial,
	})
}

// advanceSerial moves the sequence behind a single-column integer primary key
// past the highest loaded value. Loading explicit ids does not touch the
// sequence, so without this the next ordinary INSERT would collide.
func advanceSerial(ctx context.Context, tx *sql.Tx, quotedTable string, pkColumns []string, quote func(string) string) error {
	if len(pkColumns) != 1 {
		return nil
	}
	col := pkColumns[0]
	var seq sql.NullString
	// pg_get_serial_sequence takes the *unquoted-identifier text* form of table and column.
	if err := tx.QueryRowContext(ctx, `SELECT pg_get_serial_sequence($1, $2)`, quotedTable, col).Scan(&seq); err != nil || !seq.Valid {
		return nil // no owned sequence (e.g. natural/text key): nothing to repair
	}
	q := fmt.Sprintf(`SELECT setval($1, COALESCE((SELECT MAX(%s) FROM %s), 0) + 1, false)`, quote(col), quotedTable)
	if _, err := tx.ExecContext(ctx, q, seq.String); err != nil {
		return fmt.Errorf("advancing sequence %s: %w", seq.String, err)
	}
	return nil
}

var _ adapters.RowWriter = (*Writer)(nil)

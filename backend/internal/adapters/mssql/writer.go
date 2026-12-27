// SPDX-License-Identifier: AGPL-3.0-only

package mssql

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
)

// Writer is the write-capable counterpart of Adapter, used only by dump import.
type Writer struct{ *Adapter }

func NewWriter(dsn string) (*Writer, error) {
	a, err := New(dsn)
	if err != nil {
		return nil, err
	}
	return &Writer{a}, nil
}

func (w *Writer) BeginTx(ctx context.Context) (adapters.TxWriter, error) {
	return common.BeginSQLTx(ctx, w.db, common.Dialect{
		Quote:       quoteIdent,
		Placeholder: placeholder,
		MaxParams:   2000, // SQL Server allows 2100 parameters per statement
		BeforeLoad:  allowIdentityInsert,
	})
}

// allowIdentityInsert lets a dump's explicit key values go into an IDENTITY
// column. SQL Server refuses them unless IDENTITY_INSERT is ON for that table,
// which is session-scoped and allowed for one table at a time, so it is switched
// on before the table's first insert and off again right after it is loaded. The
// identity counter moves past the highest explicit value by itself.
func allowIdentityInsert(ctx context.Context, tx *sql.Tx, quotedTable string, columns []string) (func(context.Context) error, error) {
	var identityCol sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT TOP 1 name FROM sys.identity_columns WHERE object_id = OBJECT_ID(@p1)`, quotedTable).Scan(&identityCol)
	if err == sql.ErrNoRows || !identityCol.Valid {
		return nil, nil // no identity column
	}
	if err != nil {
		return nil, err
	}
	loadsIt := false
	for _, c := range columns {
		if strings.EqualFold(c, identityCol.String) {
			loadsIt = true
		}
	}
	if !loadsIt {
		return nil, nil
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("SET IDENTITY_INSERT %s ON", quotedTable)); err != nil {
		return nil, err
	}
	return func(ctx context.Context) error {
		_, err := tx.ExecContext(ctx, fmt.Sprintf("SET IDENTITY_INSERT %s OFF", quotedTable))
		return err
	}, nil
}

var _ adapters.RowWriter = (*Writer)(nil)

// SPDX-License-Identifier: AGPL-3.0-only

package sqlite

import (
	"context"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
)

// Writer is the write-capable counterpart of Adapter, used only by dump import.
type Writer struct{ *Adapter }

// NewWriter also accepts a file that does not exist yet: an import may create a new database.
func NewWriter(dsn string) (*Writer, error) {
	a, err := open(dsn)
	if err != nil {
		return nil, err
	}
	return &Writer{a}, nil
}

func (w *Writer) BeginTx(ctx context.Context) (adapters.TxWriter, error) {
	return common.BeginSQLTx(ctx, w.db, common.Dialect{
		Quote:       quoteIdent,
		Placeholder: func(int) string { return "?" },
		MaxParams:   30000, // SQLite's default limit is 32766
		// Dumps of other engines (and older dumps of SQLite) hold real times. The driver would
		// store them as "2026-01-31 00:00:00 +0000 UTC", which SQLite's own date functions reject.
		ConvertArg: func(v any) any {
			if t, ok := v.(time.Time); ok {
				return t.UTC().Format("2006-01-02 15:04:05.999999999")
			}
			return v
		},
	})
}

var _ adapters.RowWriter = (*Writer)(nil)

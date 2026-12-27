// SPDX-License-Identifier: AGPL-3.0-only

package mysql

import (
	"context"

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
		Placeholder: func(int) string { return "?" },
		MaxParams:   60000, // protocol limit is 65535
	})
}

var _ adapters.RowWriter = (*Writer)(nil)

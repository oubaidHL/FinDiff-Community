// SPDX-License-Identifier: AGPL-3.0-only

package oracle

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

// BeginTx: Oracle has no multi-row VALUES, so rows go in with INSERT ALL (which
// limits a statement to 999 bind columns in total), and it has no boolean type,
// so a bool becomes the usual NUMBER(1) 1/0.
//
// Identity columns and sequences are NOT advanced after loading explicit keys:
// doing so needs DDL, and Oracle commits DDL implicitly, which would break the
// all-or-nothing guarantee of an import. The import log says so.
func (w *Writer) BeginTx(ctx context.Context) (adapters.TxWriter, error) {
	return common.BeginSQLTx(ctx, w.db, common.Dialect{
		Quote:       quoteIdent,
		Placeholder: placeholder,
		MaxParams:   990,
		BuildInsert: common.BuildInsertAll,
		ConvertArg: func(v any) any {
			if b, ok := v.(bool); ok {
				if b {
					return 1
				}
				return 0
			}
			return v
		},
	})
}

var _ adapters.RowWriter = (*Writer)(nil)

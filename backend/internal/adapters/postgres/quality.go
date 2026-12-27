// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
)

func (a *Adapter) CountDuplicateKeys(ctx context.Context, table string, columns []string) (int64, error) {
	return common.CountDuplicateKeys(ctx, a.db, quoteIdent, table, columns)
}

func (a *Adapter) CountNulls(ctx context.Context, table, column string) (int64, error) {
	return common.CountNulls(ctx, a.db, quoteIdent, table, column)
}

func (a *Adapter) CountOutOfRange(ctx context.Context, table, column string, min, max *float64) (int64, error) {
	return common.CountOutOfRange(ctx, a.db, quoteIdent, table, column, min, max)
}

func (a *Adapter) MaxValue(ctx context.Context, table, column string) (interface{}, error) {
	return common.MaxValue(ctx, a.db, quoteIdent, table, column)
}

var (
	_ adapters.QualityChecker = (*Adapter)(nil)
	_ adapters.MaxValueReader = (*Adapter)(nil)
)

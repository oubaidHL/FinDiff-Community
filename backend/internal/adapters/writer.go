// SPDX-License-Identifier: AGPL-3.0-only

package adapters

import "context"

// RowWriter is the write side used ONLY by dump import. It is deliberately a
// separate type from DBAdapter: every DBAdapter is read-only by contract and
// routes through the readonly statement guard, whereas a RowWriter inserts and
// deletes. It is constructed from a separate, explicitly configured write
// connection, never from the monitoring connection.
//
// It embeds DBAdapter so an import can read the target's schema (to validate a
// dump against it) over the same credentials it will write with.
type RowWriter interface {
	DBAdapter
	// BeginTx starts one transaction. Import uses one per table so a failing
	// table leaves the target exactly as it was for that table.
	BeginTx(ctx context.Context) (TxWriter, error)
}

type TxWriter interface {
	// ClearTable deletes every row (DELETE, not TRUNCATE: it is transactional on every engine).
	ClearTable(ctx context.Context, table string) error
	// InsertRows inserts rows whose values are in the same order as columns.
	InsertRows(ctx context.Context, table string, columns []string, rows [][]any) error
	// ExecDDL runs one DDL statement inside this transaction. It is only used when
	// the engine's DDL is transactional (see DDLWriter.TransactionalDDL).
	ExecDDL(ctx context.Context, stmt string) error
	// AfterLoad lets an engine repair state that explicit-key inserts leave
	// behind (e.g. Postgres sequences). pkColumns may be empty.
	AfterLoad(ctx context.Context, table string, pkColumns []string) error
	Commit() error
	Rollback() error
}

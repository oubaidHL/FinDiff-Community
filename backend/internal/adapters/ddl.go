// SPDX-License-Identifier: AGPL-3.0-only

package adapters

import "context"

// TableDef is the source engine's description of one table: enough to create
// it again on the same engine. Names of tables inside the statements are tokens
// (see dumpfmt.Definition): {{self}} for the table itself and {{t:NAME}} for
// another table, where NAME is that table's qualified name as the adapter lists it.
type TableDef struct {
	Create string
	After  []string // indexes and foreign keys, to run after the data is loaded
}

// TableDefiner is implemented by every read adapter that can describe its tables.
// It only runs SELECTs on catalog views, so it stays inside the read-only guard.
type TableDefiner interface {
	// TableDefinition describes one table, named as TableMetadata.QualifiedName names it.
	TableDefinition(ctx context.Context, qualifiedName string) (*TableDef, error)
}

// DDLWriter is implemented by write adapters that can create tables for an
// import. It is only used on the engine the dump came from.
type DDLWriter interface {
	// TransactionalDDL reports whether CREATE TABLE can run inside the import
	// transaction and be rolled back with it. Where it cannot (MySQL, MariaDB and
	// Oracle commit DDL implicitly) the import creates tables first and drops
	// them again if the load fails.
	TransactionalDDL() bool
	// NewTableName is the qualified name under which a dump table is created here,
	// for example the connected user's own schema on Oracle.
	NewTableName(ctx context.Context, dumpName string) (string, error)
	// QuoteTable renders a qualified table name as the engine writes it in SQL.
	QuoteTable(name string) string
	// ExecDDL runs one statement outside any transaction.
	ExecDDL(ctx context.Context, stmt string) error
}

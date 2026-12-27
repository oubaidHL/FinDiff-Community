// SPDX-License-Identifier: AGPL-3.0-only

// Package adapters defines the engine-agnostic contract every database
// adapter (postgres, mysql, mssql, oracle, sqlite) implements. It has no
// dependency on any specific driver so it can be imported by both the
// concrete engine packages and the registry without an import cycle.
package adapters

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ErrChecksumNotSupported is returned by TableChecksum when the engine has
// no cheap in-database hash aggregate available (currently SQLite, which has
// no built-in hash function). Callers must treat this as "always do the full
// paginated comparison" rather than an error — it's a missing optimization,
// not a failure.
var ErrChecksumNotSupported = errors.New("table checksum not supported by this engine")

type ColumnMetadata struct {
	SchemaName   string
	TableName    string
	ColumnName   string
	DataType     string
	IsPrimaryKey bool
}

type TableMetadata struct {
	SchemaName string
	TableName  string
	Columns    []ColumnMetadata
}

// QualifiedName is the canonical identifier stored as table_mappings.raw_table_name
// and passed back into FetchTableRows/FetchTableHash — "schema.table" when the
// engine reports a schema, otherwise just "table" (MySQL/MariaDB DSNs are
// already scoped to one database; SQLite has no schema concept).
func (t TableMetadata) QualifiedName() string {
	if t.SchemaName == "" {
		return t.TableName
	}
	return t.SchemaName + "." + t.TableName
}

// Readable returns the tables that may be read by the name a user gave: the ones in the
// scanned list. Names with a dot of their own are left out, because "mysql.user" as one
// name cannot be told from the table user in the database mysql.
func Readable(scanned []TableMetadata) map[string]TableMetadata {
	m := make(map[string]TableMetadata, len(scanned))
	for _, t := range scanned {
		if !strings.Contains(t.SchemaName+t.TableName, ".") {
			m[t.QualifiedName()] = t
		}
	}
	return m
}

// ErrUnknownTable says that a name is not in the scanned table list. A login can often
// read more than the monitored database, so such a name is never passed to a query.
func ErrUnknownTable(name string) error {
	return fmt.Errorf("table %q is not in the table list of this database, so FinDiff does not read it", name)
}

// ForeignKey is one FK constraint discovered in the live schema: FromTable
// (qualified, matching TableMetadata.QualifiedName) has a column that
// references ToTable's column. Used to suggest Table Groups — tables linked
// by foreign keys usually belong to the same business module (e.g. loan
// origination) even though nothing in the app's own metadata says so.
type ForeignKey struct {
	FromTable  string
	FromColumn string
	ToTable    string
	ToColumn   string
}

// Aborter is implemented by adapters whose driver may keep waiting for the server after its context
// has ended. Abort cuts the connections; the adapter cannot be used afterwards.
type Aborter interface{ Abort() }

// DBAdapter is a read-only view onto a monitored database. Implementations
// must never issue anything other than SELECT statements; see
// internal/readonly for the shared statement guard every adapter must route
// its queries through.
type DBAdapter interface {
	GetMetadata(ctx context.Context) ([]TableMetadata, error)
	GetForeignKeys(ctx context.Context) ([]ForeignKey, error)
	FetchTableHash(ctx context.Context, tableName string) (string, error)
	FetchTableRows(ctx context.Context, tableName string) ([]map[string]interface{}, error)
	// CountOrphans reports how many rows in childTable have a non-NULL
	// childColumn value absent from parentTable.parentColumn — a broken
	// foreign-key reference. table/column names are the same identifiers
	// GetForeignKeys reports (QualifiedName-shaped table, bare column name).
	CountOrphans(ctx context.Context, childTable, childColumn, parentTable, parentColumn string) (int64, error)

	// TableChecksum computes a cheap, order-independent hash aggregate over
	// an entire table server-side — row count plus one combined checksum
	// value — so SnapshotDatabase can detect "nothing changed" in a single
	// round trip without ever fetching row data. It does not need to match
	// FetchTableHash/RowHash bit-for-bit: callers only ever compare it
	// against its own previous value, so a false mismatch just costs an
	// unnecessary full comparison, never a missed real change. Returns
	// ErrChecksumNotSupported where no such aggregate is available.
	TableChecksum(ctx context.Context, tableName string, columns []string) (rowCount int64, checksum string, err error)

	// FetchTableRowsPage returns up to limit rows ordered by pkColumns
	// ascending, strictly after the given key (nil for the first page).
	// This is keyset/seek pagination, not OFFSET — fetching page one million
	// costs the same as page one, because the database seeks via the
	// primary-key index instead of scanning and discarding every prior row.
	// It's what lets the diff engine stream a multi-billion-row table in
	// fixed-size batches instead of materializing it in memory.
	FetchTableRowsPage(ctx context.Context, tableName string, pkColumns []string, after map[string]interface{}, limit int) ([]map[string]interface{}, error)

	Close() error
}

// WholeReader is implemented by every engine. It is how a read in pages is checked, and the way out
// when pages do not give the whole table.
type WholeReader interface {
	CountRows(ctx context.Context, tableName string) (int64, error)
	// EachRow reads the whole table with one query, in no order, and hands its rows over in portions.
	EachRow(ctx context.Context, tableName string, portion int, handle func([]map[string]interface{}) error) error
}

// InvalidObject is a database object (view, procedure, function, package,
// trigger, ...) the engine itself has flagged as broken — most notably
// Oracle's compiled PL/SQL objects, which move to INVALID status when a
// dependency changes underneath them until recompiled.
type InvalidObject struct {
	Owner      string
	ObjectName string
	ObjectType string
}

// InvalidObjectsSupport is implemented only by adapters whose engine tracks
// a persistent invalid/broken status for compiled objects (currently
// Oracle). Callers should type-assert a DBAdapter against this rather than
// adding a no-op method to every adapter — most engines have no equivalent
// concept, and faking one would be misleading.
type InvalidObjectsSupport interface {
	ListInvalidObjects(ctx context.Context) ([]InvalidObject, error)
}

// SCNIncrementalSupport is Oracle-only (Tier 3): every Oracle table
// automatically tracks a System Change Number per row (or per data block,
// by default) via the ORA_ROWSCN pseudo-column, so FinDiff can fetch just
// the rows that changed since the last scan without requiring the source
// schema to maintain any watermark column of its own — a real advantage
// for large, already-deployed Oracle schemas FinDiff can't ask anyone to
// modify. Exposed as an optional capability rather than added to the core
// DBAdapter, since no other engine has an equivalent concept.
type SCNIncrementalSupport interface {
	// SupportsRowLevelSCN reports whether the table was created WITH
	// ROWDEPENDENCIES (row-level SCN granularity) rather than the Oracle
	// default (block-level: every row sharing a data block reports the
	// same ORA_ROWSCN, so a change to one row makes its whole block's rows
	// reappear as candidates). Both work correctly — row-level granularity
	// just means fewer unnecessary candidate rows per change. FinDiff
	// never issues DDL against a monitored database, so it can only
	// detect this, never enable it.
	SupportsRowLevelSCN(ctx context.Context, tableName string) (bool, error)

	// FetchRowsChangedSinceSCN returns up to limit rows whose ORA_ROWSCN
	// exceeds sinceSCN, ordered by ORA_ROWSCN, plus the highest ORA_ROWSCN
	// actually seen in the page returned (0 if the page is empty) to use
	// as next run's cursor.
	FetchRowsChangedSinceSCN(ctx context.Context, tableName string, sinceSCN int64, limit int) (rows []map[string]interface{}, maxSeenSCN int64, err error)
}

// ChangedRow is one row Change Tracking reported since a version, already
// resolved to either its current data (insert/update) or nil (delete —
// the row is gone, so Change Tracking never has post-change data for it;
// the caller must already know the old data from its own prior state).
type ChangedRow struct {
	PrimaryKey map[string]interface{} // pk column name -> value, always present
	Data       map[string]interface{} // full current row; nil for a delete
	Deleted    bool
}

// ChangeTrackingSupport is MSSQL-only (Tier 3): SQL Server's native Change
// Tracking feature reports exactly which rows changed since a version,
// including true deletes — something neither the generic watermark
// strategy nor Oracle's ORA_ROWSCN can see without a periodic full
// reconciliation pass. FinDiff never issues DDL against a monitored
// database (enabling Change Tracking requires ALTER DATABASE/ALTER TABLE),
// so this can only detect and use an already-enabled setup, never turn it
// on itself — that's a decision for the database's own DBA.
type ChangeTrackingSupport interface {
	SupportsChangeTracking(ctx context.Context, tableName string) (bool, error)
	CurrentChangeVersion(ctx context.Context) (int64, error)

	// FetchRowsChangedSinceVersion returns every row Change Tracking has
	// recorded as changed since sinceVersion. If sinceVersion is older
	// than the table's retention window, err wraps
	// ErrChangeTrackingVersionExpired so the caller can fall back to a
	// full reconciliation scan instead of silently missing changes.
	FetchRowsChangedSinceVersion(ctx context.Context, tableName string, pkColumns []string, sinceVersion int64) (rows []ChangedRow, maxVersion int64, err error)
}

// ErrChangeTrackingVersionExpired means the requested version is older
// than CHANGETRACKING_MINVALIDVERSION for the table — its change history
// no longer covers the gap, so only a full reconciliation scan can be
// trusted to see everything that happened since the last run.
var ErrChangeTrackingVersionExpired = errors.New("change tracking version has expired; a full reconciliation scan is required")

// QualityChecker runs the read-only data-quality counts behind the Data
// Integrity rules. Table and column names must already have been validated
// against the live schema by the caller (they are quoted, not parameterised,
// because identifiers cannot be bound). Implemented by every adapter.
type QualityChecker interface {
	// CountDuplicateKeys returns how many distinct key values occur more than once.
	CountDuplicateKeys(ctx context.Context, table string, columns []string) (int64, error)
	// CountNulls returns how many rows have NULL in the column.
	CountNulls(ctx context.Context, table, column string) (int64, error)
	// CountOutOfRange returns how many non-NULL rows fall below min or above max (nil = unbounded).
	CountOutOfRange(ctx context.Context, table, column string, min, max *float64) (int64, error)
}

// ChangeFeedSlot is implemented by adapters whose change feed is a server-side
// slot that holds changes until the client confirms them (PostgreSQL logical
// decoding). The server keeps every unconfirmed change, and the write-ahead log
// behind it, so a feed that is never confirmed makes the disk fill up: callers
// must advance it after processing and watch its lag.
type ChangeFeedSlot interface {
	// AdvanceChangeFeed confirms everything up to the version (a no-op if already past it).
	AdvanceChangeFeed(ctx context.Context, upto int64) error
	// ChangeFeedLagBytes is how much write-ahead log the slot is currently holding back.
	ChangeFeedLagBytes(ctx context.Context) (int64, error)
}

// MaxValueReader returns the largest value of a column (nil for an empty table), which is where a
// watermark or SCN scan resumes after a full one. The table and column names come from the live
// schema or are constants. Implemented by every adapter.
type MaxValueReader interface {
	MaxValue(ctx context.Context, table, column string) (interface{}, error)
}

// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/readonly"
)

type Adapter struct {
	db *sql.DB
	// cdc caches one decoded read of the change feed for the lifetime of this
	// adapter (one snapshot run), so N tables cost one decode, not N.
	cdc *cdcCache
}

func New(connStr string) (*Adapter, error) {
	// The driver's parse errors quote the address, and hide the password only where they
	// recognise it: "pass word=x" shows it. Error texts are shown to viewers.
	if _, err := pgconn.ParseConfig(connStr); err != nil {
		if file := (*fs.PathError)(nil); errors.As(err, &file) { // sslrootcert, sslcert, sslkey
			return nil, fmt.Errorf("the PostgreSQL address names a file that cannot be read: %w", file)
		}
		return nil, errors.New("the PostgreSQL address is not valid: write postgres://user:password@host:5432/database (special characters percent-encoded) or host=... port=5432 user=... password='...' dbname=...")
	}
	db, err := common.OpenDB("pgx", connStr)
	if err != nil {
		return nil, fmt.Errorf("opening postgres connection: %w", err)
	}
	return &Adapter{db: db}, nil
}

func (a *Adapter) Close() error {
	return a.db.Close()
}

func (a *Adapter) GetMetadata(ctx context.Context) ([]adapters.TableMetadata, error) {
	const query = `
		SELECT c.table_schema, c.table_name, c.column_name, c.data_type,
		       pk.column_name IS NOT NULL AS is_primary_key
		FROM information_schema.columns c
		LEFT JOIN (
			-- pg_catalog, not information_schema: the latter hides constraints on
			-- tables where the role holds only SELECT, which is exactly the
			-- read-only role FinDiff asks for.
			SELECT n.nspname AS table_schema, cl.relname AS table_name, a.attname AS column_name
			FROM pg_constraint con
			JOIN pg_class cl ON cl.oid = con.conrelid
			JOIN pg_namespace n ON n.oid = cl.relnamespace
			CROSS JOIN LATERAL unnest(con.conkey) AS k(attnum)
			JOIN pg_attribute a ON a.attrelid = cl.oid AND a.attnum = k.attnum
			WHERE con.contype = 'p'
		) pk ON pk.table_schema = c.table_schema AND pk.table_name = c.table_name AND pk.column_name = c.column_name
		WHERE c.table_schema NOT IN ('pg_catalog', 'information_schema')
		ORDER BY c.table_schema, c.table_name, c.ordinal_position`

	rows, err := a.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("querying postgres metadata: %w", err)
	}
	defer rows.Close()

	return groupColumns(rows)
}

func (a *Adapter) GetForeignKeys(ctx context.Context) ([]adapters.ForeignKey, error) {
	// pg_catalog rather than information_schema: see GetMetadata. A SELECT-only
	// role sees no foreign keys through information_schema at all.
	const query = `
		SELECT n.nspname, cl.relname, a.attname, fn.nspname, fcl.relname, fa.attname
		FROM pg_constraint con
		JOIN pg_class cl ON cl.oid = con.conrelid
		JOIN pg_namespace n ON n.oid = cl.relnamespace
		JOIN pg_class fcl ON fcl.oid = con.confrelid
		JOIN pg_namespace fn ON fn.oid = fcl.relnamespace
		CROSS JOIN LATERAL unnest(con.conkey, con.confkey) AS k(attnum, fattnum)
		JOIN pg_attribute a ON a.attrelid = cl.oid AND a.attnum = k.attnum
		JOIN pg_attribute fa ON fa.attrelid = fcl.oid AND fa.attnum = k.fattnum
		WHERE con.contype = 'f' AND n.nspname NOT IN ('pg_catalog', 'information_schema')`

	rows, err := a.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("querying postgres foreign keys: %w", err)
	}
	defer rows.Close()

	var fks []adapters.ForeignKey
	for rows.Next() {
		var fromSchema, fromTable, fromColumn, refSchema, refTable, refColumn string
		if err := rows.Scan(&fromSchema, &fromTable, &fromColumn, &refSchema, &refTable, &refColumn); err != nil {
			return nil, fmt.Errorf("scanning foreign key row: %w", err)
		}
		fks = append(fks, adapters.ForeignKey{
			FromTable:  fromSchema + "." + fromTable,
			FromColumn: fromColumn,
			ToTable:    refSchema + "." + refTable,
			ToColumn:   refColumn,
		})
	}
	return fks, rows.Err()
}

func (a *Adapter) CountOrphans(ctx context.Context, childTable, childColumn, parentTable, parentColumn string) (int64, error) {
	return common.CountOrphans(ctx, a.db, quoteIdent(childTable), quoteIdent(childColumn), quoteIdent(parentTable), quoteIdent(parentColumn))
}

func (a *Adapter) FetchTableRows(ctx context.Context, tableName string) ([]map[string]interface{}, error) {
	return common.FetchAllRows(ctx, a.db, quoteIdent(tableName))
}

func (a *Adapter) FetchTableHash(ctx context.Context, tableName string) (string, error) {
	rows, err := a.FetchTableRows(ctx, tableName)
	if err != nil {
		return "", err
	}
	return common.TableHash(rows), nil
}

// TableChecksum uses hashtextextended (built in since PG 11) on the whole
// row's text representation — one 64-bit hash per row, summed order-
// independently. Postgres promotes sum(bigint) to numeric automatically, so
// there's no overflow risk even over billions of rows. The row is named by an
// alias, which must not be a column's name: then it would mean that column only.
func (a *Adapter) TableChecksum(ctx context.Context, tableName string, columns []string) (int64, string, error) {
	row := "findiff_row"
	for slices.Contains(columns, row) {
		row += "_"
	}
	query := fmt.Sprintf(
		`SELECT count(*), coalesce(sum(hashtextextended(%s::text, 0)), 0) FROM %s %s`,
		row, quoteIdent(tableName), row)
	if err := readonly.Check(query); err != nil {
		return 0, "", err
	}

	var rowCount int64
	var checksum string
	if err := a.db.QueryRowContext(ctx, query).Scan(&rowCount, &checksum); err != nil {
		return 0, "", fmt.Errorf("computing checksum for %s: %w", tableName, err)
	}
	return rowCount, checksum, nil
}

// FetchTableRowsPage sends the last key as it was read. PostgreSQL gives a bind variable the type
// and the collation of the column it is compared with, so it always compares as it sorts.
func (a *Adapter) FetchTableRowsPage(ctx context.Context, tableName string, pkColumns []string, after map[string]interface{}, limit int) ([]map[string]interface{}, error) {
	rows, err := common.FetchRowsPage(ctx, a.db, quoteIdent(tableName), pkColumns, common.Positions(after), quoteIdent, placeholder, fmt.Sprintf("LIMIT %d", limit))
	var e *pgconn.PgError
	if len(after) > 0 && errors.As(err, &e) && (e.Code == "42883" || e.Code == "0A000" && strings.Contains(e.Message, "anonymous composite")) {
		// A few types (a composite type, a domain over an ENUM) cannot be compared with a bind variable.
		return nil, fmt.Errorf("%s: %w (%s)", tableName, common.ErrKeyNotPageable, e.Message)
	}
	return rows, err
}

// CountRows implements adapters.WholeReader.
func (a *Adapter) CountRows(ctx context.Context, tableName string) (int64, error) {
	return common.CountRows(ctx, a.db, quoteIdent(tableName))
}

// EachRow implements adapters.WholeReader.
func (a *Adapter) EachRow(ctx context.Context, tableName string, portion int, handle func([]map[string]interface{}) error) error {
	return common.EachRow(ctx, a.db, "*", quoteIdent(tableName), portion, handle)
}

func placeholder(argIndex int) string {
	return fmt.Sprintf("$%d", argIndex)
}

func groupColumns(rows *sql.Rows) ([]adapters.TableMetadata, error) {
	tables := map[string]*adapters.TableMetadata{}
	var order []string

	for rows.Next() {
		var schema, table, column, dataType string
		var isPK bool
		if err := rows.Scan(&schema, &table, &column, &dataType, &isPK); err != nil {
			return nil, fmt.Errorf("scanning metadata row: %w", err)
		}

		key := schema + "." + table
		t, ok := tables[key]
		if !ok {
			t = &adapters.TableMetadata{SchemaName: schema, TableName: table}
			tables[key] = t
			order = append(order, key)
		}
		t.Columns = append(t.Columns, adapters.ColumnMetadata{
			SchemaName:   schema,
			TableName:    table,
			ColumnName:   column,
			DataType:     dataType,
			IsPrimaryKey: isPK,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating metadata rows: %w", err)
	}

	result := make([]adapters.TableMetadata, 0, len(order))
	for _, key := range order {
		result = append(result, *tables[key])
	}
	return result, nil
}

// quoteIdent wraps a possibly "schema.table" identifier in double quotes,
// segment by segment, matching Postgres's identifier-quoting rules.
func quoteIdent(name string) string {
	return common.QuoteDotted(name, '"', '"')
}

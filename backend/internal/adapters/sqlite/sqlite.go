// SPDX-License-Identifier: AGPL-3.0-only

// Package sqlite adapts a monitored SQLite *file* (a database FinDiff is
// watching), which is a distinct concern from FinDiff's own local app-state
// store in internal/store — both happen to use the same driver.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
)

type Adapter struct {
	db *sql.DB
}

func New(dsn string) (*Adapter, error) {
	// SQLite creates a file that does not exist. For a monitored database that would turn "the file
	// was moved" into "every table was dropped", and leave a stray empty file behind.
	if path := filePath(dsn); path != "" {
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("the SQLite file %s does not exist", path)
		}
	}
	return open(dsn)
}

func open(dsn string) (*Adapter, error) {
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("opening sqlite connection: %w", err)
	}
	return &Adapter{db: db}, nil
}

// filePath is the file a connection string names, or "" when it names none (an in-memory database).
func filePath(dsn string) string {
	path, params, _ := strings.Cut(dsn, "?")
	if rest, ok := strings.CutPrefix(path, "file:"); ok {
		path = rest
		if strings.HasPrefix(path, "//") || strings.Contains(path, "%") {
			return "" // a full URI: leave it to SQLite
		}
	}
	if path == ":memory:" || strings.Contains(params, "mode=memory") || strings.Contains(params, "vfs=") {
		return ""
	}
	return path
}

func (a *Adapter) Close() error {
	return a.db.Close()
}

func (a *Adapter) GetMetadata(ctx context.Context) ([]adapters.TableMetadata, error) {
	const listTables = `
		SELECT name FROM sqlite_master
		WHERE type = 'table' AND name NOT LIKE 'sqlite_%'
		ORDER BY name`

	rows, err := a.db.QueryContext(ctx, listTables)
	if err != nil {
		return nil, fmt.Errorf("listing sqlite tables: %w", err)
	}

	var tableNames []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scanning table name: %w", err)
		}
		tableNames = append(tableNames, name)
	}
	rowsErr := rows.Err()
	rows.Close()
	if rowsErr != nil {
		return nil, fmt.Errorf("iterating sqlite tables: %w", rowsErr)
	}

	result := make([]adapters.TableMetadata, 0, len(tableNames))
	for _, table := range tableNames {
		cols, err := a.tableColumns(ctx, table)
		if err != nil {
			return nil, err
		}
		result = append(result, adapters.TableMetadata{TableName: table, Columns: cols})
	}
	return result, nil
}

func (a *Adapter) tableColumns(ctx context.Context, table string) ([]adapters.ColumnMetadata, error) {
	// PRAGMA doesn't support bind parameters; table names come from
	// sqlite_master itself (not user input) so inlining is safe here.
	query := fmt.Sprintf("PRAGMA table_info(%s)", quoteIdent(table))
	rows, err := a.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("reading table_info for %s: %w", table, err)
	}
	defer rows.Close()

	var cols []adapters.ColumnMetadata
	for rows.Next() {
		var cid int
		var name, dataType string
		var notNull int
		var dfltValue interface{}
		var pk int
		if err := rows.Scan(&cid, &name, &dataType, &notNull, &dfltValue, &pk); err != nil {
			return nil, fmt.Errorf("scanning table_info row: %w", err)
		}
		cols = append(cols, adapters.ColumnMetadata{TableName: table, ColumnName: name, DataType: dataType, IsPrimaryKey: pk != 0})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating table_info rows: %w", err)
	}
	return cols, nil
}

func (a *Adapter) GetForeignKeys(ctx context.Context) ([]adapters.ForeignKey, error) {
	tableNames, err := a.listTableNames(ctx)
	if err != nil {
		return nil, err
	}

	type implicitRef struct{ index, seq int }
	var implicit []implicitRef
	var fks []adapters.ForeignKey
	for _, table := range tableNames {
		// PRAGMA doesn't support bind parameters; table names come from
		// sqlite_master itself (not user input) so inlining is safe here.
		query := fmt.Sprintf("PRAGMA foreign_key_list(%s)", quoteIdent(table))
		rows, err := a.db.QueryContext(ctx, query)
		if err != nil {
			return nil, fmt.Errorf("reading foreign_key_list for %s: %w", table, err)
		}

		for rows.Next() {
			var id, seq int
			var refTable, fromColumn string
			var toColumn sql.NullString
			var onUpdate, onDelete, match string
			if err := rows.Scan(&id, &seq, &refTable, &fromColumn, &toColumn, &onUpdate, &onDelete, &match); err != nil {
				rows.Close()
				return nil, fmt.Errorf("scanning foreign_key_list row: %w", err)
			}
			fks = append(fks, adapters.ForeignKey{
				FromTable:  table,
				FromColumn: fromColumn,
				ToTable:    refTable,
				ToColumn:   toColumn.String,
			})
			if !toColumn.Valid { // "REFERENCES client" without a column means its primary key
				implicit = append(implicit, implicitRef{len(fks) - 1, seq})
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	for _, ref := range implicit {
		pk, err := a.primaryKey(ctx, fks[ref.index].ToTable)
		if err != nil {
			return nil, err
		}
		if ref.seq < len(pk) {
			fks[ref.index].ToColumn = pk[ref.seq]
		}
	}
	// A reference to a table that does not exist has no column to check against.
	return slices.DeleteFunc(fks, func(fk adapters.ForeignKey) bool { return fk.ToColumn == "" }), nil
}

// primaryKey returns a table's key columns in key order.
func (a *Adapter) primaryKey(ctx context.Context, table string) ([]string, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT name FROM pragma_table_info(?) WHERE pk > 0 ORDER BY pk`, table)
	if err != nil {
		return nil, fmt.Errorf("reading the primary key of %s: %w", table, err)
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		cols = append(cols, c)
	}
	return cols, rows.Err()
}

func (a *Adapter) listTableNames(ctx context.Context) ([]string, error) {
	rows, err := a.db.QueryContext(ctx, `
		SELECT name FROM sqlite_master
		WHERE type = 'table' AND name NOT LIKE 'sqlite_%'
		ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("listing sqlite tables: %w", err)
	}
	defer rows.Close()

	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scanning table name: %w", err)
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

func (a *Adapter) CountOrphans(ctx context.Context, childTable, childColumn, parentTable, parentColumn string) (int64, error) {
	return common.CountOrphans(ctx, a.db, quoteIdent(childTable), quoteIdent(childColumn), quoteIdent(parentTable), quoteIdent(parentColumn))
}

func (a *Adapter) FetchTableRows(ctx context.Context, tableName string) ([]map[string]interface{}, error) {
	list, dates, err := a.selectList(ctx, tableName)
	if err != nil {
		return nil, err
	}
	rows, err := common.FetchAllRowsSelect(ctx, a.db, list, quoteIdent(tableName))
	return withDateText(rows, dates), err
}

func (a *Adapter) FetchTableHash(ctx context.Context, tableName string) (string, error) {
	rows, err := a.FetchTableRows(ctx, tableName)
	if err != nil {
		return "", err
	}
	return common.TableHash(rows), nil
}

// TableChecksum is unsupported: SQLite has no built-in hash function to
// aggregate server-side. Callers must fall back to the full paginated
// comparison — SQLite is used here as a small dev/example source, not the
// multi-terabyte case this fast-path exists for.
func (a *Adapter) TableChecksum(ctx context.Context, tableName string, columns []string) (int64, string, error) {
	return 0, "", adapters.ErrChecksumNotSupported
}

func (a *Adapter) FetchTableRowsPage(ctx context.Context, tableName string, pkColumns []string, after map[string]interface{}, limit int) ([]map[string]interface{}, error) {
	list, dates, err := a.selectList(ctx, tableName)
	if err != nil {
		return nil, err
	}
	rows, err := common.FetchRowsPageSelect(ctx, a.db, list, quoteIdent(tableName), pkColumns, common.Positions(after), quoteIdent, placeholder, fmt.Sprintf("LIMIT %d", limit))
	return withDateText(rows, dates), err
}

// CountRows implements adapters.WholeReader.
func (a *Adapter) CountRows(ctx context.Context, tableName string) (int64, error) {
	return common.CountRows(ctx, a.db, quoteIdent(tableName))
}

// EachRow implements adapters.WholeReader.
func (a *Adapter) EachRow(ctx context.Context, tableName string, portion int, handle func([]map[string]interface{}) error) error {
	list, dates, err := a.selectList(ctx, tableName)
	if err != nil {
		return err
	}
	return common.EachRow(ctx, a.db, list, quoteIdent(tableName), portion, func(rows []map[string]interface{}) error {
		return handle(withDateText(rows, dates))
	})
}

const dateTextPrefix = "findiff:text:"

// selectList is "*", plus the plain text of every date column. The driver parses columns declared
// DATE, DATETIME or TIMESTAMP into a time and drops the text they are stored as, but in SQLite that
// text is the value: comparisons, paging and copies have to use it.
func (a *Adapter) selectList(ctx context.Context, tableName string) (list string, dates []string, err error) {
	cols, err := a.tableColumns(ctx, tableName)
	if err != nil {
		return "", nil, err
	}
	list = "*"
	for _, c := range cols {
		switch strings.ToUpper(c.DataType) {
		case "DATE", "DATETIME", "TIMESTAMP":
			// The unary plus makes it an expression, which has no declared type to parse by.
			list += ", +" + quoteIdent(c.ColumnName) + " AS " + quoteIdent(dateTextPrefix+c.ColumnName)
			dates = append(dates, c.ColumnName)
		}
	}
	return list, dates, nil
}

// withDateText moves the extra columns of selectList into the values they belong to.
func withDateText(rows []map[string]interface{}, dates []string) []map[string]interface{} {
	for _, row := range rows {
		for _, c := range dates {
			text, isText := row[dateTextPrefix+c].(string)
			if t, ok := row[c].(time.Time); ok && isText {
				row[c] = common.TextTime{Time: t, Text: text}
			}
			delete(row, dateTextPrefix+c)
		}
	}
	return rows
}

func placeholder(int) string { return "?" }

func quoteIdent(name string) string {
	// SQLite tables have no schema in front, so a dot is part of the name.
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

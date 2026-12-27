// SPDX-License-Identifier: AGPL-3.0-only

// Package mysql implements the DBAdapter interface for both MySQL and
// MariaDB — they share the same wire protocol, driver, and
// information_schema shape closely enough to need only one implementation.
package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	driver "github.com/go-sql-driver/mysql"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/readonly"
)

type Adapter struct {
	db  *sql.DB
	dsn string // kept for the binary-log client, which opens its own connection
}

func New(dsn string) (*Adapter, error) {
	// Without tcp(...) the driver takes a part of the password for the network and quotes
	// it in its error. Error texts are shown to viewers.
	cfg, err := driver.ParseDSN(dsn)
	if err != nil || (cfg.Net != "tcp" && cfg.Net != "unix") {
		return nil, errors.New("the MySQL address is not valid: write user:password@tcp(host:3306)/database, with parameters such as ?tls=true at the end")
	}
	db, err := common.OpenDB("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("opening mysql/mariadb connection: %w", err)
	}
	return &Adapter{db: db, dsn: dsn}, nil
}

func (a *Adapter) Close() error {
	return a.db.Close()
}

func (a *Adapter) GetMetadata(ctx context.Context) ([]adapters.TableMetadata, error) {
	const query = `
		SELECT table_schema, table_name, column_name, data_type, column_key = 'PRI' AS is_primary_key
		FROM information_schema.columns
		WHERE table_schema = DATABASE()
		ORDER BY table_name, ordinal_position`

	rows, err := a.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("querying mysql/mariadb metadata: %w", err)
	}
	defer rows.Close()

	tables := map[string]*adapters.TableMetadata{}
	var order []string

	for rows.Next() {
		var schema, table, column, dataType string
		var isPK bool
		if err := rows.Scan(&schema, &table, &column, &dataType, &isPK); err != nil {
			return nil, fmt.Errorf("scanning metadata row: %w", err)
		}
		t, ok := tables[table]
		if !ok {
			t = &adapters.TableMetadata{SchemaName: schema, TableName: table}
			tables[table] = t
			order = append(order, table)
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
	for _, name := range order {
		result = append(result, *tables[name])
	}
	return result, nil
}

func (a *Adapter) GetForeignKeys(ctx context.Context) ([]adapters.ForeignKey, error) {
	const query = `
		SELECT table_schema, table_name, column_name, referenced_table_schema, referenced_table_name, referenced_column_name
		FROM information_schema.key_column_usage
		WHERE table_schema = DATABASE() AND referenced_table_name IS NOT NULL`

	rows, err := a.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("querying mysql/mariadb foreign keys: %w", err)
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
	return common.CountOrphans(ctx, a.db,
		common.QuoteDotted(childTable, '`', '`'), common.QuoteDotted(childColumn, '`', '`'),
		common.QuoteDotted(parentTable, '`', '`'), common.QuoteDotted(parentColumn, '`', '`'))
}

func (a *Adapter) FetchTableRows(ctx context.Context, tableName string) ([]map[string]interface{}, error) {
	return common.FetchAllRows(ctx, prepared{a.db}, common.QuoteDotted(tableName, '`', '`'))
}

func (a *Adapter) FetchTableHash(ctx context.Context, tableName string) (string, error) {
	rows, err := a.FetchTableRows(ctx, tableName)
	if err != nil {
		return "", err
	}
	return common.TableHash(rows), nil
}

// prepared makes every read a prepared statement. The driver sends a query without arguments as
// plain text, and there MySQL rounds a FLOAT to six digits (1234567 arrives as 1234570), while a
// query with arguments, such as every page after the first, gets the exact value.
type prepared struct{ db *sql.DB }

func (p prepared) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	stmt, err := p.db.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer stmt.Close() // the rows keep it alive until they are read
	return stmt.QueryContext(ctx, args...)
}

// TableChecksum hashes each row server-side with SHA2-256, takes the first
// 64 bits (16 hex chars) as an integer, and sums those order-independently
// across all rows — cheap relative to SHA2's own cost since MySQL/MariaDB
// have no built-in 64-bit hash, and strong enough that a coincidental
// collision masking a real change is not a practical concern. Every column
// is turned into text by checksumExpr and NULL-guarded so CONCAT_WS can't
// silently collapse a NULL into an empty separator.
func (a *Adapter) TableChecksum(ctx context.Context, tableName string, columns []string) (int64, string, error) {
	if len(columns) == 0 {
		return 0, "", adapters.ErrChecksumNotSupported
	}

	types, err := a.columnTypes(ctx, tableName)
	if err != nil {
		return 0, "", err
	}
	parts := make([]string, len(columns))
	for i, c := range columns {
		parts[i] = fmt.Sprintf("IFNULL(%s, 0x01)", checksumExpr(quoteIdent(c), types[c]))
	}
	rowExpr := fmt.Sprintf("CONCAT_WS(0x1f, %s)", strings.Join(parts, ", "))

	query := fmt.Sprintf(
		`SELECT count(*), coalesce(SUM(CAST(CONV(SUBSTRING(SHA2(%s, 256), 1, 16), 16, 10) AS UNSIGNED)), 0) FROM %s`,
		rowExpr, quoteIdent(tableName))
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

func (a *Adapter) columnTypes(ctx context.Context, tableName string) (map[string]string, error) {
	schema, table, _ := strings.Cut(tableName, ".")
	return common.ColumnTypes(ctx, a.db,
		`SELECT column_name, data_type FROM information_schema.columns WHERE table_schema = ? AND table_name = ?`, schema, table)
}

// RoundedColumns lists the columns whose values FinDiff read rounded to six digits up to version
// 1.1.1: FLOAT, but not FLOAT(10,2), whose text shows every decimal it has.
func (a *Adapter) RoundedColumns(ctx context.Context, tableName string) ([]string, error) {
	schema, table, _ := strings.Cut(tableName, ".")
	types, err := common.ColumnTypes(ctx, a.db, `
		SELECT column_name, data_type FROM information_schema.columns
		WHERE table_schema = ? AND table_name = ? AND data_type = 'float' AND numeric_scale IS NULL`, schema, table)
	return slices.Collect(maps.Keys(types)), err
}

// checksumExpr is a column as text, without losing anything a change could show up in: a plain CAST
// to CHAR turns invalid UTF-8 (so, most binary values) into NULL and rounds a FLOAT to six digits.
func checksumExpr(col, dataType string) string {
	switch strings.ToLower(dataType) {
	case "binary", "varbinary", "tinyblob", "blob", "mediumblob", "longblob", "bit", "geometry":
		return "HEX(" + col + ")"
	case "float":
		return "CAST(" + col + " + 0E0 AS CHAR)" // as a DOUBLE
	}
	return "CAST(" + col + " AS CHAR)"
}

func (a *Adapter) FetchTableRowsPage(ctx context.Context, tableName string, pkColumns []string, after map[string]interface{}, limit int) ([]map[string]interface{}, error) {
	position, err := a.position(ctx, tableName, pkColumns, after)
	if err != nil {
		return nil, err
	}
	return common.FetchRowsPage(ctx, prepared{a.db}, common.QuoteDotted(tableName, '`', '`'), pkColumns, position, quoteIdent, placeholder, fmt.Sprintf("LIMIT %d", limit))
}

// position prepares the last key of a page, or a stored scan position, for the next query. An ENUM
// or SET is sorted by its number (the place in its list) but compared with a text by the alphabet,
// so it is compared by its number. A DECIMAL and a BIT arrive as []byte: compared with a text, a
// number is turned into a DOUBLE, which has too few digits.
func (a *Adapter) position(ctx context.Context, tableName string, pkColumns []string, after map[string]interface{}) (map[string]common.Position, error) {
	schema, table, ok := strings.Cut(tableName, ".")
	if !ok {
		schema, table = "", tableName
	}
	rows, err := a.db.QueryContext(ctx, `SELECT column_name, data_type, column_type FROM information_schema.columns WHERE table_schema = IF(? = '', DATABASE(), ?) AND table_name = ?`, schema, schema, table)
	if err != nil {
		return nil, fmt.Errorf("reading column types: %w", err)
	}
	defer rows.Close()
	out := make(map[string]common.Position, len(after))
	for rows.Next() {
		var column, dataType, definition string
		if err := rows.Scan(&column, &dataType, &definition); err != nil {
			return nil, fmt.Errorf("reading column types: %w", err)
		}
		if !slices.Contains(pkColumns, column) {
			continue
		}
		v := after[column]
		p := common.Position{Value: v}
		text, isText := v.(string)
		b, isBytes := v.([]byte)
		if isBytes {
			text = string(b)
		}
		col := quoteIdent(column)
		switch dataType = strings.ToLower(dataType); dataType {
		case "enum", "set":
			if v == nil {
				break
			}
			members := listMembers(definition)
			number, ok := memberNumber(dataType, members, text)
			if !ok {
				return nil, fmt.Errorf("%s: %w (a value that is not in the list of %s)", tableName, common.ErrKeyNotPageable, column)
			}
			if dataType == "set" {
				p.After, p.Same = fmt.Sprintf("%s + 0 > %d", col, number), fmt.Sprintf("%s + 0 = %d", col, number)
				break
			}
			// The numbers that follow, one by one: so the index of the key can be used.
			p.After, p.Same = "1 = 0", fmt.Sprintf("%s = %d", col, number)
			var next []string
			for n := number + 1; n <= uint64(len(members)); n++ {
				next = append(next, fmt.Sprint(n))
			}
			if len(next) > 0 {
				p.After = col + " IN (" + strings.Join(next, ", ") + ")"
			}
		case "decimal":
			if isText || isBytes {
				p.Value = text
				p.Bind = "CAST(%s AS " + strings.NewReplacer(" unsigned", "", " zerofill", "").Replace(strings.ToLower(definition)) + ")"
			}
		case "bit":
			if isBytes {
				var n uint64
				for _, x := range b {
					n = n<<8 | uint64(x)
				}
				p.Value = n
			}
		case "tinyint", "smallint", "mediumint", "int", "bigint", "year", "float", "double":
			if isText || isBytes {
				if n, err := strconv.ParseInt(text, 10, 64); err == nil {
					p.Value = n
				} else if n, err := strconv.ParseUint(text, 10, 64); err == nil {
					p.Value = n
				} else if f, err := strconv.ParseFloat(text, 64); err == nil {
					p.Value = f
				}
			}
		case "date", "datetime", "timestamp", "time", "char", "varchar", "tinytext", "text", "mediumtext", "longtext",
			"binary", "varbinary", "tinyblob", "blob", "mediumblob", "longblob", "uuid", "inet4", "inet6":
		default:
			return nil, fmt.Errorf("%s: %w (%s)", tableName, common.ErrKeyNotPageable, dataType)
		}
		out[column] = p
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading column types: %w", err)
	}
	if len(after) == 0 {
		return nil, nil
	}
	for _, c := range pkColumns {
		if _, ok := out[c]; !ok {
			return nil, fmt.Errorf("%s: the type of the key column %s could not be read", tableName, c)
		}
	}
	return out, nil
}

// listMembers reads the texts of enum('new','it”s') in their order.
func listMembers(definition string) []string {
	_, list, _ := strings.Cut(definition, "(")
	list = strings.TrimSuffix(strings.TrimSpace(list), ")")
	var out []string
	for len(list) > 1 && list[0] == '\'' {
		var member strings.Builder
		i := 1
		for ; i < len(list); i++ {
			if list[i] == '\'' {
				if i+1 >= len(list) || list[i+1] != '\'' {
					break
				}
				i++
			}
			member.WriteByte(list[i])
		}
		out = append(out, member.String())
		list = strings.TrimPrefix(list[min(i+1, len(list)):], ",")
	}
	return out
}

// memberNumber is the number by which MySQL sorts a value: for an ENUM its place in the list, from
// 1, with 0 for a value that was not allowed; for a SET one bit for each member.
func memberNumber(dataType string, members []string, value string) (uint64, bool) {
	if dataType == "enum" {
		i := slices.Index(members, value)
		return uint64(i + 1), i >= 0 || value == ""
	}
	var number uint64
	if value == "" {
		return 0, true
	}
	for _, m := range strings.Split(value, ",") {
		i := slices.Index(members, m)
		if i < 0 {
			return 0, false
		}
		number |= 1 << i
	}
	return number, true
}

// CountRows implements adapters.WholeReader.
func (a *Adapter) CountRows(ctx context.Context, tableName string) (int64, error) {
	return common.CountRows(ctx, a.db, quoteIdent(tableName))
}

// EachRow implements adapters.WholeReader.
func (a *Adapter) EachRow(ctx context.Context, tableName string, portion int, handle func([]map[string]interface{}) error) error {
	return common.EachRow(ctx, prepared{a.db}, "*", quoteIdent(tableName), portion, handle)
}

func placeholder(int) string { return "?" }

func quoteIdent(name string) string {
	return common.QuoteDotted(name, '`', '`')
}

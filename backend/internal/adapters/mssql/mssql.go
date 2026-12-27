// SPDX-License-Identifier: AGPL-3.0-only

package mssql

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	mssqldb "github.com/microsoft/go-mssqldb"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/readonly"
)

type Adapter struct {
	db    *sql.DB
	conns *common.Conns
}

func New(dsn string) (*Adapter, error) {
	connector, err := mssqldb.NewConnector(dsn)
	if err != nil {
		return nil, fmt.Errorf("opening mssql connection: %w", err)
	}
	conns := &common.Conns{}
	connector.Dialer = conns
	return &Adapter{db: common.OpenConnector(connector), conns: conns}, nil
}

// Abort cuts the connections, see adapters.Aborter.
func (a *Adapter) Abort() { a.conns.Cut() }

func (a *Adapter) Close() error {
	return a.db.Close()
}

func (a *Adapter) GetMetadata(ctx context.Context) ([]adapters.TableMetadata, error) {
	const query = `
		SELECT c.TABLE_SCHEMA, c.TABLE_NAME, c.COLUMN_NAME, c.DATA_TYPE,
		       CASE WHEN pk.COLUMN_NAME IS NOT NULL THEN 1 ELSE 0 END AS IS_PRIMARY_KEY
		FROM INFORMATION_SCHEMA.COLUMNS c
		LEFT JOIN (
			SELECT ku.TABLE_SCHEMA, ku.TABLE_NAME, ku.COLUMN_NAME
			FROM INFORMATION_SCHEMA.TABLE_CONSTRAINTS tc
			JOIN INFORMATION_SCHEMA.KEY_COLUMN_USAGE ku
			  ON tc.CONSTRAINT_NAME = ku.CONSTRAINT_NAME AND tc.TABLE_SCHEMA = ku.TABLE_SCHEMA
			WHERE tc.CONSTRAINT_TYPE = 'PRIMARY KEY'
		) pk ON pk.TABLE_SCHEMA = c.TABLE_SCHEMA AND pk.TABLE_NAME = c.TABLE_NAME AND pk.COLUMN_NAME = c.COLUMN_NAME
		ORDER BY c.TABLE_SCHEMA, c.TABLE_NAME, c.ORDINAL_POSITION`

	rows, err := a.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("querying mssql metadata: %w", err)
	}
	defer rows.Close()

	tables := map[string]*adapters.TableMetadata{}
	var order []string

	for rows.Next() {
		var schema, table, column, dataType string
		var isPK int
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
			IsPrimaryKey: isPK != 0,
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

func (a *Adapter) GetForeignKeys(ctx context.Context) ([]adapters.ForeignKey, error) {
	const query = `
		SELECT
			sch1.name, tab1.name, col1.name,
			sch2.name, tab2.name, col2.name
		FROM sys.foreign_key_columns fkc
		JOIN sys.tables tab1 ON fkc.parent_object_id = tab1.object_id
		JOIN sys.schemas sch1 ON tab1.schema_id = sch1.schema_id
		JOIN sys.columns col1 ON fkc.parent_object_id = col1.object_id AND fkc.parent_column_id = col1.column_id
		JOIN sys.tables tab2 ON fkc.referenced_object_id = tab2.object_id
		JOIN sys.schemas sch2 ON tab2.schema_id = sch2.schema_id
		JOIN sys.columns col2 ON fkc.referenced_object_id = col2.object_id AND fkc.referenced_column_id = col2.column_id`

	rows, err := a.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("querying mssql foreign keys: %w", err)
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
		common.QuoteDotted(childTable, '[', ']'), common.QuoteDotted(childColumn, '[', ']'),
		common.QuoteDotted(parentTable, '[', ']'), common.QuoteDotted(parentColumn, '[', ']'))
}

func (a *Adapter) FetchTableRows(ctx context.Context, tableName string) ([]map[string]interface{}, error) {
	return common.FetchAllRows(ctx, a.db, common.QuoteDotted(tableName, '[', ']'))
}

func (a *Adapter) FetchTableHash(ctx context.Context, tableName string) (string, error) {
	rows, err := a.FetchTableRows(ctx, tableName)
	if err != nil {
		return "", err
	}
	return common.TableHash(rows), nil
}

// TableChecksum hashes each row server-side with HASHBYTES('SHA2_256', ...),
// takes the first 8 bytes as a signed BIGINT, widens to DECIMAL(38,0) before
// summing (BIGINT alone would risk overflowing across enough rows on a huge
// table; DECIMAL(38,0) has headroom to spare), and sums order-independently
// across all rows. CHECKSUM_AGG(CHECKSUM(*)) is the more obvious native
// tool for this but Microsoft's own docs note its distribution is weak
// enough to not recommend it for change detection at scale — HASHBYTES is
// slightly more code but a real cryptographic hash underneath.
func (a *Adapter) TableChecksum(ctx context.Context, tableName string, columns []string) (int64, string, error) {
	if len(columns) == 0 {
		return 0, "", adapters.ErrChecksumNotSupported
	}

	schema, table := splitQualified(tableName)
	types, err := columnTypes(ctx, a.db, schema, table)
	if err != nil {
		return 0, "", err
	}
	parts := make([]string, len(columns))
	for i, c := range columns {
		expr, ok := checksumExpr(quoteIdent(c), types[c])
		if !ok {
			return 0, "", adapters.ErrChecksumNotSupported
		}
		parts[i] = "ISNULL(" + expr + ", N'\x01')"
	}
	rowExpr := fmt.Sprintf("CONCAT_WS(CHAR(31), %s)", strings.Join(parts, ", "))

	query := fmt.Sprintf(
		`SELECT count(*), coalesce(SUM(CAST(CONVERT(BIGINT, SUBSTRING(HASHBYTES('SHA2_256', %s), 1, 8)) AS DECIMAL(38,0))), 0) FROM %s`,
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

// checksumExpr is a column as text, without losing anything a change could show up in. By default SQL
// Server rounds money to 2 decimals and floats to 6 digits, cuts datetime to the minute and reads
// bytes as characters, so a smaller change would leave the checksum, and with it the whole table,
// "unchanged". ok is false for a type whose values cannot all be written exactly.
func checksumExpr(col, dataType string) (expr string, ok bool) {
	switch strings.ToLower(dataType) {
	case "money", "smallmoney":
		return "CONVERT(NVARCHAR(MAX), " + col + ", 2)", true // 4 decimals
	case "float", "real":
		// 17 digits. Not NVARCHAR(MAX): there a negative number is an "arithmetic overflow".
		return "CONVERT(NVARCHAR(MAX), CONVERT(NVARCHAR(50), " + col + ", 3))", true
	case "datetime", "smalldatetime":
		return "CONVERT(NVARCHAR(MAX), " + col + ", 126)", true // ISO 8601 with milliseconds
	case "binary", "varbinary", "image", "timestamp", "rowversion", "hierarchyid", "geometry", "geography":
		return "CONVERT(NVARCHAR(MAX), CONVERT(VARBINARY(MAX), " + col + "), 2)", true // hex
	case "sql_variant":
		return "", false // any type, each with its own rounding
	}
	return "CONVERT(NVARCHAR(MAX), " + col + ")", true
}

// FetchTableRowsPage uses OFFSET 0 ROWS FETCH NEXT ... — OFFSET is always
// zero regardless of how deep the scan is; the keyset WHERE clause is what
// actually advances the position, so this stays a constant-cost seek rather
// than degrading like true OFFSET-based paging would over a huge table.
func (a *Adapter) FetchTableRowsPage(ctx context.Context, tableName string, pkColumns []string, after map[string]interface{}, limit int) ([]map[string]interface{}, error) {
	position, err := a.position(ctx, tableName, pkColumns, after)
	if err != nil {
		return nil, err
	}
	return common.FetchRowsPage(ctx, a.db, quoteIdent(tableName), pkColumns, position, quoteIdent, placeholder, fmt.Sprintf("OFFSET 0 ROWS FETCH NEXT %d ROWS ONLY", limit))
}

// position prepares the last key of a page, or a stored scan position, for the next query. SQL
// Server compares by the "larger" type of the two sides: the driver sends every text as NVARCHAR, so
// a VARCHAR column with a SQL_... collation was compared by the rules of Unicode but sorted by its
// own; a DATETIME was compared as the DATETIMEOFFSET the driver sends, with a rounding of its own;
// a DECIMAL arrives as text in a []byte and went back as VARBINARY, some other number. So every
// value is first turned into the type and collation of its column.
func (a *Adapter) position(ctx context.Context, tableName string, pkColumns []string, after map[string]interface{}) (map[string]common.Position, error) {
	schema, table := splitQualified(tableName)
	rows, err := a.db.QueryContext(ctx, `
		SELECT column_name, data_type, COALESCE(collation_name, ''), COALESCE(numeric_precision, 0), COALESCE(numeric_scale, 0)
		FROM information_schema.columns WHERE table_schema = @p1 AND table_name = @p2`, schema, table)
	if err != nil {
		return nil, fmt.Errorf("reading column types: %w", err)
	}
	defer rows.Close()
	out := make(map[string]common.Position, len(after))
	for rows.Next() {
		var column, dataType, collation string
		var precision, scale int
		if err := rows.Scan(&column, &dataType, &collation, &precision, &scale); err != nil {
			return nil, fmt.Errorf("reading column types: %w", err)
		}
		if !slices.Contains(pkColumns, column) {
			continue
		}
		v := after[column]
		p := common.Position{Value: v}
		text, isText := v.(string)
		if b, ok := v.([]byte); ok {
			text = string(b)
		}
		dataType = strings.ToLower(dataType)
		switch dataType {
		case "date", "datetime", "datetime2", "smalldatetime", "datetimeoffset", "time":
			if t, err := time.Parse(time.RFC3339Nano, text); isText && err == nil {
				p.Value = t
			}
			if t, ok := p.Value.(time.Time); ok && dataType == "time" {
				p.Value = t.Format("15:04:05.9999999") // it is read as a full date
			}
			p.Bind = "CAST(%s AS " + dataType + ")"
		case "decimal", "numeric":
			p.Value, p.Bind = text, fmt.Sprintf("CAST(%%s AS DECIMAL(%d,%d))", precision, scale)
		case "money", "smallmoney", "uniqueidentifier", "hierarchyid", "real":
			if _, ok := v.([]byte); ok && strings.HasSuffix(dataType, "money") {
				p.Value = text
			}
			p.Bind = "CAST(%s AS " + dataType + ")"
		case "timestamp", "rowversion":
			if isText {
				p.Value = []byte(text) // a stored position is the bytes as text
			}
		case "char", "varchar", "text":
			p.Bind = "CONVERT(VARCHAR(8000), %s COLLATE " + collation + ")"
		case "nchar", "nvarchar", "ntext":
			p.Bind = "%s COLLATE " + collation
		case "bit", "tinyint", "smallint", "int", "bigint", "float", "binary", "varbinary":
		default: // sql_variant sorts by the type of each value first, and the driver does not tell it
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

func columnTypes(ctx context.Context, db *sql.DB, schema, table string) (map[string]string, error) {
	return common.ColumnTypes(ctx, db,
		`SELECT column_name, data_type FROM information_schema.columns WHERE table_schema = @p1 AND table_name = @p2`, schema, table)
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
	return fmt.Sprintf("@p%d", argIndex)
}

func quoteIdent(name string) string {
	return common.QuoteDotted(name, '[', ']')
}

// SupportsChangeTracking checks sys.change_tracking_tables rather than
// requiring the caller to have already enabled it — FinDiff never issues
// the ALTER DATABASE/ALTER TABLE statements that would turn Change
// Tracking on itself; that decision belongs to the database's own DBA.
func (a *Adapter) SupportsChangeTracking(ctx context.Context, tableName string) (bool, error) {
	schema, table := splitQualified(tableName)
	const query = `
		SELECT COUNT(*)
		FROM sys.change_tracking_tables ctt
		JOIN sys.tables t ON t.object_id = ctt.object_id
		JOIN sys.schemas s ON s.schema_id = t.schema_id
		WHERE s.name = @p1 AND t.name = @p2`

	var count int
	if err := a.db.QueryRowContext(ctx, query, schema, table).Scan(&count); err != nil {
		return false, fmt.Errorf("checking change tracking status for %s: %w", tableName, err)
	}
	return count > 0, nil
}

func (a *Adapter) CurrentChangeVersion(ctx context.Context) (int64, error) {
	var version int64
	if err := a.db.QueryRowContext(ctx, `SELECT CHANGE_TRACKING_CURRENT_VERSION()`).Scan(&version); err != nil {
		return 0, fmt.Errorf("reading current change tracking version: %w", err)
	}
	return version, nil
}

// FetchRowsChangedSinceVersion joins CHANGETABLE's change feed back to the
// live table to get current data for inserts/updates; a delete has no
// current row to join to; the LEFT JOIN correctly yields NULLs for it
// (adapters.ChangedRow.Deleted signals that case) rather than silently
// omitting it — Change Tracking is precise about deletes in a way neither
// the generic watermark strategy nor Oracle's ORA_ROWSCN can be. A row that is
// deleted while this query runs has no current row either, although its last
// recorded change is still an update: __ct_gone tells that, too.
func (a *Adapter) FetchRowsChangedSinceVersion(ctx context.Context, tableName string, pkColumns []string, sinceVersion int64) ([]adapters.ChangedRow, int64, error) {
	quotedTable := quoteIdent(tableName)

	pkSelectList := make([]string, len(pkColumns))
	joinConds := make([]string, len(pkColumns))
	for i, c := range pkColumns {
		q := quoteIdent(c)
		pkSelectList[i] = fmt.Sprintf("CT.%s AS __ct_pk_%d", q, i)
		joinConds[i] = fmt.Sprintf("t.%s = CT.%s", q, q)
	}

	query := fmt.Sprintf(
		`SELECT %s, CT.SYS_CHANGE_OPERATION AS __ct_op, CT.SYS_CHANGE_VERSION AS __ct_version,
		 CASE WHEN t.%s IS NULL THEN 1 ELSE 0 END AS __ct_gone, t.*
		 FROM CHANGETABLE(CHANGES %s, @p1) AS CT
		 LEFT JOIN %s t ON %s
		 ORDER BY CT.SYS_CHANGE_VERSION`,
		strings.Join(pkSelectList, ", "), quoteIdent(pkColumns[0]), quotedTable, quotedTable, strings.Join(joinConds, " AND "))

	if err := readonly.Check(query); err != nil {
		return nil, 0, err
	}

	rawRows, err := a.db.QueryContext(ctx, query, sinceVersion)
	if err != nil {
		if isChangeTrackingVersionExpired(err) {
			return nil, 0, fmt.Errorf("%w: %v", adapters.ErrChangeTrackingVersionExpired, err)
		}
		return nil, 0, fmt.Errorf("fetching changes for %s: %w", tableName, err)
	}
	defer rawRows.Close()

	scanned, err := common.ScanRows(rawRows)
	if err != nil {
		return nil, 0, err
	}

	result := make([]adapters.ChangedRow, 0, len(scanned))
	var maxVersion int64
	for _, row := range scanned {
		op, _ := row["__ct_op"].(string)
		gone, _ := toInt64(row["__ct_gone"])
		if v, err := toInt64(row["__ct_version"]); err == nil && v > maxVersion {
			maxVersion = v
		}

		pk := make(map[string]interface{}, len(pkColumns))
		for i, c := range pkColumns {
			pk[c] = row[fmt.Sprintf("__ct_pk_%d", i)]
			delete(row, fmt.Sprintf("__ct_pk_%d", i))
		}
		delete(row, "__ct_op")
		delete(row, "__ct_version")
		delete(row, "__ct_gone")

		if op == "D" || gone == 1 {
			result = append(result, adapters.ChangedRow{PrimaryKey: pk, Deleted: true})
			continue
		}
		result = append(result, adapters.ChangedRow{PrimaryKey: pk, Data: row})
	}
	return result, maxVersion, nil
}

func isChangeTrackingVersionExpired(err error) bool {
	// go-mssqldb surfaces server errors as *mssql.Error with the SQL Server
	// error number; 22105 is "The version ... is not valid for table ...
	// because it is too old" — checking the message text is the resilient
	// option across driver versions that may format the error type
	// differently, since the error message text itself is stable (owned
	// by SQL Server, not the driver).
	return strings.Contains(err.Error(), "is not valid for table") || strings.Contains(err.Error(), "22105")
}

func toInt64(v interface{}) (int64, error) {
	switch n := v.(type) {
	case int64:
		return n, nil
	case int32:
		return int64(n), nil
	case float64:
		return int64(n), nil
	case []byte:
		var out int64
		_, err := fmt.Sscanf(string(n), "%d", &out)
		return out, err
	case string:
		var out int64
		_, err := fmt.Sscanf(n, "%d", &out)
		return out, err
	default:
		return 0, fmt.Errorf("unhandled version type %T", v)
	}
}

// splitQualified splits a "schema.table"-shaped identifier (as
// TableMetadata.QualifiedName produces for MSSQL) back into its parts.
func splitQualified(name string) (schema, table string) {
	for i := len(name) - 1; i >= 0; i-- {
		if name[i] == '.' {
			return name[:i], name[i+1:]
		}
	}
	return "dbo", name
}

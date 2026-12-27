// SPDX-License-Identifier: AGPL-3.0-only

package oracle

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	go_ora "github.com/sijms/go-ora/v2"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/readonly"
)

type Adapter struct {
	db    *sql.DB
	conns *common.Conns
}

func New(dsn string) (*Adapter, error) {
	// The driver's own parse error quotes the whole address, password included, and
	// error texts are shown to viewers and kept in System Health.
	if _, err := url.Parse(dsn); err != nil {
		return nil, errors.New("the Oracle address is not valid: special characters in the user name or password must be percent-encoded (% is %25, @ is %40)")
	}
	conns := &common.Conns{}
	connector := go_ora.NewConnector(dsn).(*go_ora.OracleConnector)
	connector.Dialer(conns)
	db := common.OpenConnector(sameRules{connector})
	return &Adapter{db: db, conns: conns}, nil
}

// sameRules sets every new session to the plain binary order of texts and to the decimal point. With
// the settings of a country ORDER BY sorts texts like a dictionary while > still compares bytes, and
// a number sent as text can have the wrong separator: both make pages skip rows. It only concerns
// this session, and every user may do it.
type sameRules struct{ driver.Connector }

func (s sameRules) Connect(ctx context.Context) (driver.Conn, error) {
	c, err := s.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	if e, ok := c.(driver.ExecerContext); ok {
		if _, err := e.ExecContext(ctx, `ALTER SESSION SET NLS_SORT = BINARY NLS_COMP = BINARY NLS_NUMERIC_CHARACTERS = '.,'`, nil); err != nil {
			c.Close()
			return nil, fmt.Errorf("setting the order of texts for this session: %w", err)
		}
	}
	return c, nil
}

// Abort cuts the connections, see adapters.Aborter.
func (a *Adapter) Abort() { a.conns.Cut() }

func (a *Adapter) Close() error {
	return a.db.Close()
}

func (a *Adapter) GetMetadata(ctx context.Context) ([]adapters.TableMetadata, error) {
	const query = `
		SELECT c.owner AS table_schema, c.table_name, c.column_name, c.data_type,
		       CASE WHEN pk.column_name IS NOT NULL THEN 1 ELSE 0 END AS is_primary_key
		FROM all_tab_columns c
		LEFT JOIN (
			SELECT acc.owner, acc.table_name, acc.column_name
			FROM all_cons_columns acc
			JOIN all_constraints ac
			  ON ac.constraint_name = acc.constraint_name AND ac.owner = acc.owner
			WHERE ac.constraint_type = 'P'
		) pk ON pk.owner = c.owner AND pk.table_name = c.table_name AND pk.column_name = c.column_name
		WHERE c.owner NOT IN ('SYS', 'SYSTEM')
		  AND c.owner NOT IN (SELECT username FROM all_users WHERE oracle_maintained = 'Y')
		  AND c.table_name NOT LIKE 'BIN$%'
		ORDER BY c.owner, c.table_name, c.column_id`

	rows, err := a.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("querying oracle metadata: %w", err)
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
			ac.owner, ac.table_name, acc.column_name,
			r_ac.owner, r_ac.table_name, r_acc.column_name
		FROM all_constraints ac
		JOIN all_cons_columns acc ON ac.constraint_name = acc.constraint_name AND ac.owner = acc.owner
		JOIN all_constraints r_ac ON ac.r_constraint_name = r_ac.constraint_name AND ac.r_owner = r_ac.owner
		JOIN all_cons_columns r_acc ON r_ac.constraint_name = r_acc.constraint_name AND r_ac.owner = r_acc.owner AND acc.position = r_acc.position
		WHERE ac.constraint_type = 'R' AND ac.owner NOT IN ('SYS', 'SYSTEM')
		  AND ac.owner NOT IN (SELECT username FROM all_users WHERE oracle_maintained = 'Y')`

	rows, err := a.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("querying oracle foreign keys: %w", err)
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
		common.QuoteDotted(childTable, '"', '"'), common.QuoteDotted(childColumn, '"', '"'),
		common.QuoteDotted(parentTable, '"', '"'), common.QuoteDotted(parentColumn, '"', '"'))
}

func (a *Adapter) FetchTableRows(ctx context.Context, tableName string) ([]map[string]interface{}, error) {
	return common.FetchAllRows(ctx, a.db, common.QuoteDotted(tableName, '"', '"'))
}

func (a *Adapter) FetchTableHash(ctx context.Context, tableName string) (string, error) {
	rows, err := a.FetchTableRows(ctx, tableName)
	if err != nil {
		return "", err
	}
	return common.TableHash(rows), nil
}

// TableChecksum hashes each row server-side with STANDARD_HASH(...,'SHA256')
// and sums the first 60 bits (15 hex chars — kept one digit shy of 64 bits
// so TO_NUMBER's hex format model can't overflow) order-independently across
// all rows. Oracle NUMBER has arbitrary precision, so the SUM itself has no
// realistic overflow ceiling regardless of table size. Date/timestamp
// columns are formatted explicitly (TO_CHAR with a fixed mask) rather than
// relying on implicit conversion, which depends on session NLS settings and
// would make the checksum silently environment-dependent otherwise.
func (a *Adapter) TableChecksum(ctx context.Context, tableName string, columns []string) (int64, string, error) {
	if len(columns) == 0 {
		return 0, "", adapters.ErrChecksumNotSupported
	}

	owner, table := splitQualified(tableName)
	types, err := common.ColumnTypes(ctx, a.db,
		`SELECT column_name, data_type FROM all_tab_columns WHERE owner = :1 AND table_name = :2`, owner, table)
	if err != nil {
		return 0, "", err
	}
	parts := make([]string, len(columns))
	for i, c := range columns {
		expr, ok := checksumExpr(quoteIdent(c), types[c])
		if !ok {
			return 0, "", adapters.ErrChecksumNotSupported
		}
		parts[i] = "NVL(" + expr + ",CHR(1))"
	}
	rowExpr := strings.Join(parts, " || CHR(31) || ")

	query := fmt.Sprintf(
		`SELECT count(*), NVL(SUM(TO_NUMBER(SUBSTR(RAWTOHEX(STANDARD_HASH(%s,'SHA256')),1,15),'XXXXXXXXXXXXXXX')),0) FROM %s`,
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

// checksumExpr is a column as text, without losing anything a change could show up in: by default
// Oracle writes a DATE without its time of day and with a two-digit year. ok is false for a type
// whose content cannot be written as text.
func checksumExpr(col, dataType string) (expr string, ok bool) {
	switch {
	case dataType == "DATE":
		return "TO_CHAR(" + col + ",'SYYYY-MM-DD HH24:MI:SS')", true
	case strings.HasSuffix(dataType, "WITH TIME ZONE"):
		return "TO_CHAR(" + col + ",'SYYYY-MM-DD HH24:MI:SS.FF9 TZH:TZM')", true
	case strings.HasPrefix(dataType, "TIMESTAMP"):
		return "TO_CHAR(" + col + ",'SYYYY-MM-DD HH24:MI:SS.FF9')", true
	case dataType == "RAW":
		return "RAWTOHEX(" + col + ")", true
	case dataType == "BLOB", dataType == "BFILE":
		return "", false
	}
	return "TO_CHAR(" + col + ")", true
}

// FetchTableRowsPage uses the ANSI FETCH FIRST ... ROWS ONLY row-limiting
// clause (Oracle 12c+, well within range for anything worth calling an
// 8TB-scale Oracle deployment) rather than the older ROWNUM-subquery idiom
// — it composes cleanly with the ORDER BY the keyset predicate requires.
func (a *Adapter) FetchTableRowsPage(ctx context.Context, tableName string, pkColumns []string, after map[string]interface{}, limit int) ([]map[string]interface{}, error) {
	position, err := a.position(ctx, tableName, pkColumns, after)
	if err != nil {
		return nil, err
	}
	return common.FetchRowsPage(ctx, a.db, quoteIdent(tableName), pkColumns, position, quoteIdent, placeholder, fmt.Sprintf("FETCH FIRST %d ROWS ONLY", limit))
}

// position prepares the last key of a page, or a stored scan position, for the next query. DATE and
// TIMESTAMP have no time zone, but the driver sends a time together with one and Oracle then
// compares in the zone of the session: outside UTC, rows were skipped or read again for ever. As
// text (how a position is stored) Oracle would read them in the session's date format. So they are
// sent as text with an explicit format. BINARY_FLOAT and BINARY_DOUBLE have values that a NUMBER,
// which the driver sends, does not have. Texts are compared as they are sorted because every
// session is set to the binary rule, see New.
func (a *Adapter) position(ctx context.Context, tableName string, pkColumns []string, after map[string]interface{}) (map[string]common.Position, error) {
	owner, table := splitQualified(tableName)
	types, err := common.ColumnTypes(ctx, a.db, `SELECT column_name, data_type FROM all_tab_columns WHERE owner = NVL(:1, SYS_CONTEXT('USERENV', 'CURRENT_SCHEMA')) AND table_name = :2`, owner, table)
	if err != nil {
		return nil, err
	}
	out := make(map[string]common.Position, len(after))
	for _, column := range pkColumns {
		dataType := types[column]
		v := after[column]
		p := common.Position{Value: v}
		at, isTime := v.(time.Time)
		text, isText := v.(string)
		if parsed, err := time.Parse(time.RFC3339Nano, text); isText && err == nil {
			at, isTime = parsed, true
		}
		switch {
		case dataType == "DATE":
			if isTime {
				p.Value, p.Bind = yearFirst(at, "-01-02 15:04:05"), "TO_DATE(%s, 'SYYYY-MM-DD HH24:MI:SS')"
			}
		case strings.HasSuffix(dataType, "TIME ZONE"):
			if isTime {
				p.Value, p.Bind = yearFirst(at.UTC(), "-01-02 15:04:05.000000000"), "FROM_TZ(TO_TIMESTAMP(%s, 'SYYYY-MM-DD HH24:MI:SS.FF9'), 'UTC')"
			}
		case strings.HasPrefix(dataType, "TIMESTAMP"):
			if isTime {
				p.Value, p.Bind = yearFirst(at, "-01-02 15:04:05.000000000"), "TO_TIMESTAMP(%s, 'SYYYY-MM-DD HH24:MI:SS.FF9')"
			}
		case dataType == "BINARY_FLOAT", dataType == "BINARY_DOUBLE":
			if f, ok := asFloat(v); ok {
				p.Value, p.Bind = f, "TO_"+dataType+"(%s)"
			}
		case dataType == "NVARCHAR2", dataType == "NCHAR":
			if isText {
				p.Value = go_ora.NVarChar(text)
			}
		case dataType == "NUMBER", dataType == "FLOAT", dataType == "VARCHAR2", dataType == "CHAR", dataType == "RAW",
			strings.HasPrefix(dataType, "INTERVAL"), dataType == "ROWID", dataType == "UROWID":
		default:
			return nil, fmt.Errorf("%s: %w (%s)", tableName, common.ErrKeyNotPageable, dataType)
		}
		out[column] = p
	}
	if len(after) == 0 {
		return nil, nil
	}
	return out, nil
}

// yearFirst writes a time for the format SYYYY, which has years before our era too.
func yearFirst(t time.Time, rest string) string {
	return fmt.Sprintf("%04d", t.Year()) + t.Format(rest)
}

// asFloat is a binary number as text that Oracle reads back exactly.
func asFloat(v interface{}) (string, bool) {
	var f float64
	switch x := v.(type) {
	case float32:
		f = float64(x)
	case float64:
		f = x
	case string: // a stored position
		parsed, err := strconv.ParseFloat(x, 64)
		if err != nil {
			return "", false
		}
		f = parsed
	default:
		return "", false
	}
	switch {
	case math.IsNaN(f):
		return "Nan", true
	case math.IsInf(f, 0):
		if f < 0 {
			return "-Inf", true
		}
		return "Inf", true
	}
	return strconv.FormatFloat(f, 'e', -1, 64), true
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
	return fmt.Sprintf(":%d", argIndex)
}

func quoteIdent(name string) string {
	return common.QuoteDotted(name, '"', '"')
}

// SupportsRowLevelSCN checks ALL_TABLES.DEPENDENCIES rather than
// USER_TABLES, since a monitored table's owner isn't necessarily the
// connected user (raw_table_name is schema-qualified, e.g. FINDIFF.TBL_LOANS
// — see adapters.TableMetadata.QualifiedName).
func (a *Adapter) SupportsRowLevelSCN(ctx context.Context, tableName string) (bool, error) {
	owner, table := splitQualified(tableName)

	const query = `SELECT dependencies FROM all_tables WHERE owner = :1 AND table_name = :2`
	var dependencies string
	if err := a.db.QueryRowContext(ctx, query, owner, table).Scan(&dependencies); err != nil {
		return false, fmt.Errorf("checking ROWDEPENDENCIES for %s: %w", tableName, err)
	}
	return dependencies == "ENABLED", nil
}

// FetchRowsChangedSinceSCN deliberately selects ORA_ROWSCN alongside t.* —
// FetchTableRowsPage's shared "SELECT * FROM table" helper can't be reused
// here because a pseudo-column has to be requested explicitly; it's never
// included in a plain *.
func (a *Adapter) FetchRowsChangedSinceSCN(ctx context.Context, tableName string, sinceSCN int64, limit int) ([]map[string]interface{}, int64, error) {
	quoted := quoteIdent(tableName)
	query := fmt.Sprintf(
		`SELECT t.*, ORA_ROWSCN FROM %s t WHERE ORA_ROWSCN > :1 ORDER BY ORA_ROWSCN FETCH FIRST %d ROWS ONLY`,
		quoted, limit)
	if err := readonly.Check(query); err != nil {
		return nil, 0, err
	}

	rows, err := a.db.QueryContext(ctx, query, sinceSCN)
	if err != nil {
		return nil, 0, fmt.Errorf("fetching rows changed since SCN for %s: %w", tableName, err)
	}
	defer rows.Close()

	result, err := common.ScanRows(rows)
	if err != nil {
		return nil, 0, err
	}
	if result == nil {
		result = make([]map[string]interface{}, 0)
	}

	// ORA_ROWSCN must not leak into the row data used for hashing/diffing:
	// under the (default) block-level granularity, every row sharing a
	// block reports the same, ever-changing SCN, which would make
	// genuinely-unchanged rows hash differently every time a neighbor in
	// their block changed — a false-positive UPDATE on every scan.
	var maxSeenSCN int64
	for _, row := range result {
		if scn, err := toInt64(row["ORA_ROWSCN"]); err == nil && scn > maxSeenSCN {
			maxSeenSCN = scn
		}
		delete(row, "ORA_ROWSCN")
	}
	return result, maxSeenSCN, nil
}

// splitQualified splits a "SCHEMA.TABLE"-shaped identifier (as
// TableMetadata.QualifiedName produces for Oracle) back into its parts.
func splitQualified(name string) (schema, table string) {
	for i := len(name) - 1; i >= 0; i-- {
		if name[i] == '.' {
			return name[:i], name[i+1:]
		}
	}
	return "", name
}

// toInt64 handles the handful of numeric types go-ora may hand back for a
// NUMBER pseudo-column value depending on its magnitude.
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
		return 0, fmt.Errorf("unhandled ORA_ROWSCN type %T", v)
	}
}

// ListInvalidObjects reports every PL/SQL object (view, procedure, function,
// package, package body, trigger, ...) currently in INVALID status — Oracle
// marks a compiled object invalid whenever something it depends on changes
// underneath it, until the object is recompiled. Implements
// adapters.InvalidObjectsSupport; no other engine has an equivalent concept.
func (a *Adapter) ListInvalidObjects(ctx context.Context) ([]adapters.InvalidObject, error) {
	const query = `
		SELECT owner, object_name, object_type
		FROM all_objects
		WHERE status = 'INVALID' AND owner NOT IN ('SYS', 'SYSTEM') AND oracle_maintained = 'N'
		ORDER BY owner, object_type, object_name`

	rows, err := a.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("querying oracle invalid objects: %w", err)
	}
	defer rows.Close()

	result := make([]adapters.InvalidObject, 0)
	for rows.Next() {
		var obj adapters.InvalidObject
		if err := rows.Scan(&obj.Owner, &obj.ObjectName, &obj.ObjectType); err != nil {
			return nil, fmt.Errorf("scanning invalid object row: %w", err)
		}
		result = append(result, obj)
	}
	return result, rows.Err()
}

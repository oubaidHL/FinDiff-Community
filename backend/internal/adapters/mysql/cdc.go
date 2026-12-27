// SPDX-License-Identifier: AGPL-3.0-only

package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/rand"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	gomysql "github.com/go-mysql-org/go-mysql/mysql"
	"github.com/go-mysql-org/go-mysql/replication"
	driver "github.com/go-sql-driver/mysql"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
)

// The change feed (opt-in, set up by the database's own DBA; FinDiff issues no DDL):
//
//	log_bin = ON, binlog_format = ROW   (the defaults of MySQL 8)
//	a login with REPLICATION SLAVE and REPLICATION CLIENT, and SELECT on the monitored tables
//
// Same approach as the PostgreSQL feed: the binary log is only asked WHICH ROWS changed
// (table, operation, primary key); their current content is re-read from the table, so
// no value passes through the binlog's own encoding and cannot cause a false difference.
// Unlike a PostgreSQL slot, the binary log is position based: the server keeps nothing for
// FinDiff, so it cannot fill the source's disk. If the position has been purged (or the
// table was altered, truncated, or changed by statement-based logging) the caller does a
// full scan instead.

const (
	cdcOverall     = 2 * time.Minute
	cdcMaxKeys     = 200000
	cdcStreamQuiet = 15 * time.Second
)

func unavailable(format string, a ...any) error {
	return fmt.Errorf("%w: %s", adapters.ErrChangeTrackingVersionExpired, fmt.Sprintf(format, a...))
}

// A version packs the binlog file number and the position into one int64:
// the file's numeric suffix in the high 32 bits, the byte position in the low 32.
var fileNum = regexp.MustCompile(`^(.*\.)(\d+)$`)

type binlogPos struct {
	file string
	pos  uint32
}

func encodeVersion(file string, pos uint32) (int64, error) {
	m := fileNum.FindStringSubmatch(file)
	if m == nil {
		return 0, fmt.Errorf("unexpected binary log file name %q", file)
	}
	n, err := strconv.ParseInt(m[2], 10, 32)
	if err != nil {
		return 0, err
	}
	return n<<32 | int64(pos), nil
}

// decodeVersion needs a sample file name from the same server to get the prefix and zero padding.
func decodeVersion(v int64, sampleFile string) (binlogPos, error) {
	m := fileNum.FindStringSubmatch(sampleFile)
	if m == nil {
		return binlogPos{}, fmt.Errorf("unexpected binary log file name %q", sampleFile)
	}
	return binlogPos{file: fmt.Sprintf("%s%0*d", m[1], len(m[2]), v>>32), pos: uint32(v & 0xFFFFFFFF)}, nil
}

func (a *Adapter) serverFeedReady(ctx context.Context) error {
	var logBin int
	var format, image string
	if err := a.db.QueryRowContext(ctx, `SELECT @@log_bin, @@binlog_format, @@binlog_row_image`).Scan(&logBin, &format, &image); err != nil {
		return unavailable("cannot read server settings: %v", err)
	}
	if logBin != 1 {
		return unavailable("the binary log is off (log_bin)")
	}
	if !strings.EqualFold(format, "ROW") {
		return unavailable("binlog_format is %q, the change feed needs ROW", format)
	}
	return nil
}

// masterStatus reads the current binary log file and position. MySQL 8.2 renamed the statement.
func (a *Adapter) masterStatus(ctx context.Context) (binlogPos, error) {
	for _, stmt := range []string{"SHOW BINARY LOG STATUS", "SHOW MASTER STATUS"} {
		rows, err := a.db.QueryContext(ctx, stmt)
		if err != nil {
			continue
		}
		pos, perr := scanStatus(rows)
		rows.Close()
		if perr == nil {
			return pos, nil
		}
	}
	return binlogPos{}, unavailable("cannot read the binary log position (does the login have REPLICATION CLIENT?)")
}

func scanStatus(rows *sql.Rows) (binlogPos, error) {
	cols, err := rows.Columns()
	if err != nil || !rows.Next() {
		return binlogPos{}, errors.New("no status row")
	}
	vals := make([]sql.RawBytes, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return binlogPos{}, err
	}
	p, err := strconv.ParseUint(string(vals[1]), 10, 32)
	if err != nil || string(vals[0]) == "" {
		return binlogPos{}, errors.New("unparseable status")
	}
	return binlogPos{file: string(vals[0]), pos: uint32(p)}, nil
}

func (a *Adapter) SupportsChangeTracking(ctx context.Context, tableName string) (bool, error) {
	if a.serverFeedReady(ctx) != nil {
		return false, nil
	}
	if _, err := a.masterStatus(ctx); err != nil {
		return false, nil
	}
	return true, nil
}

func (a *Adapter) CurrentChangeVersion(ctx context.Context) (int64, error) {
	if err := a.serverFeedReady(ctx); err != nil {
		return 0, err
	}
	p, err := a.masterStatus(ctx)
	if err != nil {
		return 0, err
	}
	return encodeVersion(p.file, p.pos)
}

type pkColumn struct {
	name     string
	index    int // zero-based ordinal in the table
	unsigned bool
	bits     int
	text     bool
}

// tableColumns reads the column order and the primary-key columns' types. Row events carry
// values by position only, so this is how a position becomes a name.
func (a *Adapter) tableColumns(ctx context.Context, schema, table string, pkNames []string) (int, []pkColumn, error) {
	rows, err := a.db.QueryContext(ctx,
		`SELECT column_name, data_type, column_type, COALESCE(character_set_name, '') FROM information_schema.columns WHERE table_schema = ? AND table_name = ? ORDER BY ordinal_position`, schema, table)
	if err != nil {
		return 0, nil, unavailable("cannot read the table's columns: %v", err)
	}
	defer rows.Close()
	type col struct{ name, dtype, ctype, charset string }
	var cols []col
	for rows.Next() {
		var c col
		if err := rows.Scan(&c.name, &c.dtype, &c.ctype, &c.charset); err != nil {
			return 0, nil, err
		}
		cols = append(cols, c)
	}
	out := make([]pkColumn, 0, len(pkNames))
	for _, pk := range pkNames {
		found := false
		for i, c := range cols {
			if !strings.EqualFold(c.name, pk) {
				continue
			}
			found = true
			pc := pkColumn{name: c.name, index: i, unsigned: strings.Contains(strings.ToLower(c.ctype), "unsigned")}
			switch strings.ToLower(c.dtype) {
			case "tinyint":
				pc.bits = 8
			case "smallint":
				pc.bits = 16
			case "mediumint":
				pc.bits = 24
			case "int", "integer":
				pc.bits = 32
			case "bigint":
				pc.bits = 64
			case "char", "varchar":
				// The binary log holds the bytes of the column's own character set. Taken for UTF-8, a key
				// such as "é" would not be found in the table and be reported as deleted.
				if !slices.Contains([]string{"utf8", "utf8mb3", "utf8mb4", "ascii"}, c.charset) {
					return 0, nil, unavailable("a key in the character set %s is not supported by the change feed", c.charset)
				}
				pc.text = true
			default:
				return 0, nil, unavailable("primary-key type %q is not supported by the change feed", c.dtype)
			}
			out = append(out, pc)
		}
		if !found {
			return 0, nil, unavailable("key column %q not found", pk)
		}
	}
	return len(cols), out, nil
}

// keyFromRow converts one binlog row image into the key's Go values.
func keyFromRow(row []interface{}, pks []pkColumn) ([]any, error) {
	vals := make([]any, len(pks))
	for i, pk := range pks {
		if pk.index >= len(row) || row[pk.index] == nil {
			return nil, errors.New("a key column is missing from a binlog row image")
		}
		v := row[pk.index]
		if pk.text {
			switch x := v.(type) {
			case string:
				vals[i] = x
			case []byte:
				vals[i] = string(x)
			default:
				return nil, fmt.Errorf("unexpected text key value %T", v)
			}
			continue
		}
		var n int64
		switch x := v.(type) {
		case int8:
			n = int64(x)
		case int16:
			n = int64(x)
		case int32:
			n = int64(x)
		case int64:
			n = x
		case uint8:
			n = int64(x)
		case uint16:
			n = int64(x)
		case uint32:
			n = int64(x)
		case uint64:
			n = int64(x)
		default:
			return nil, fmt.Errorf("unexpected integer key value %T", v)
		}
		if pk.unsigned && pk.bits < 64 {
			n &= int64(1)<<pk.bits - 1 // the client sees unsigned columns as signed
		}
		if pk.unsigned && pk.bits == 64 && n < 0 {
			vals[i] = uint64(n)
			continue
		}
		vals[i] = n
	}
	return vals, nil
}

var txControl = regexp.MustCompile(`(?i)^\s*(BEGIN|COMMIT|ROLLBACK|SAVEPOINT|RELEASE|XA\b|FLUSH|SET\b)`)

// FetchRowsChangedSinceVersion replays the binary log from sinceVersion up to the position it
// had when this call started, and resolves the keys that were touched against the table.
func (a *Adapter) FetchRowsChangedSinceVersion(ctx context.Context, tableName string, pkColumns []string, sinceVersion int64) ([]adapters.ChangedRow, int64, error) {
	if err := a.serverFeedReady(ctx); err != nil {
		return nil, 0, err
	}
	target, err := a.masterStatus(ctx)
	if err != nil {
		return nil, 0, err
	}
	targetVersion, err := encodeVersion(target.file, target.pos)
	if err != nil {
		return nil, 0, unavailable("%v", err)
	}
	if sinceVersion <= 0 {
		return nil, 0, unavailable("there is no earlier position to read from")
	}
	if sinceVersion >= targetVersion {
		return nil, targetVersion, nil // nothing has been logged since
	}
	start, err := decodeVersion(sinceVersion, target.file)
	if err != nil {
		return nil, 0, unavailable("%v", err)
	}

	schema, table, ok := strings.Cut(tableName, ".")
	if !ok {
		return nil, 0, unavailable("expected schema.table, got %q", tableName)
	}
	columnCount, pks, err := a.tableColumns(ctx, schema, table, pkColumns)
	if err != nil {
		return nil, 0, err
	}

	cfg, err := a.syncerConfig(ctx)
	if err != nil {
		return nil, 0, unavailable("%v", err)
	}
	syncer := replication.NewBinlogSyncer(cfg)
	defer syncer.Close()
	streamer, err := syncer.StartSync(gomysql.Position{Name: start.file, Pos: start.pos})
	if err != nil {
		return nil, 0, unavailable("cannot start reading the binary log at %s:%d (purged, or no REPLICATION SLAVE privilege?): %v", start.file, start.pos, err)
	}

	ctx, cancel := context.WithTimeout(ctx, cdcOverall)
	defer cancel()
	keys := map[string]common.KeyTuple{}
	current := start.file
	lower := strings.ToLower(table)

	// optional: an after-image under binlog_row_image=MINIMAL omits unchanged columns, key included.
	addKeys := func(rows [][]interface{}, step, offset int, optional bool) error {
		for i := offset; i < len(rows); i += step {
			vals, err := keyFromRow(rows[i], pks)
			if err != nil {
				if optional {
					continue
				}
				return unavailable("%v", err)
			}
			k := common.NewKeyTuple(vals)
			keys[k.Canon] = k
			if len(keys) > cdcMaxKeys {
				return unavailable("more than %d changed rows are waiting; a full scan is cheaper", cdcMaxKeys)
			}
		}
		return nil
	}

	for {
		evCtx, evCancel := context.WithTimeout(ctx, cdcStreamQuiet)
		ev, err := streamer.GetEvent(evCtx)
		evCancel()
		if err != nil {
			return nil, 0, unavailable("reading the binary log failed: %v", err)
		}
		switch e := ev.Event.(type) {
		case *replication.RotateEvent:
			current = string(e.NextLogName)
		case *replication.QueryEvent:
			q := string(e.Query)
			if txControl.MatchString(q) {
				break
			}
			// DDL on the table, or a statement-based write we cannot read row by row.
			if strings.Contains(strings.ToLower(q), lower) {
				return nil, 0, unavailable("the binary log contains a statement on %s (%.60s): the table was altered or logged by statement", tableName, strings.TrimSpace(q))
			}
		case *replication.RowsEvent:
			if string(e.Table.Schema) != schema || !strings.EqualFold(string(e.Table.Table), table) {
				break
			}
			if int(e.ColumnCount) != columnCount {
				return nil, 0, unavailable("the table's column count changed (%d now, %d in the log)", columnCount, e.ColumnCount)
			}
			switch ev.Header.EventType {
			case replication.WRITE_ROWS_EVENTv1, replication.WRITE_ROWS_EVENTv2, replication.DELETE_ROWS_EVENTv1, replication.DELETE_ROWS_EVENTv2:
				err = addKeys(e.Rows, 1, 0, false)
			case replication.UPDATE_ROWS_EVENTv1, replication.UPDATE_ROWS_EVENTv2:
				// rows alternate: before image, after image. The before image always names the key; the
				// after image names the new key when it changed (a key change deletes one and adds the other).
				if err = addKeys(e.Rows, 2, 0, false); err != nil {
					return nil, 0, err
				}
				err = addKeys(e.Rows, 2, 1, true)
			}
			if err != nil {
				return nil, 0, err
			}
		}
		if current == target.file && ev.Header.LogPos >= target.pos {
			break
		}
		if v, verr := encodeVersion(current, ev.Header.LogPos); verr == nil && v >= targetVersion {
			break
		}
	}

	if len(keys) == 0 {
		return nil, targetVersion, nil
	}
	rows, err := common.ResolveChangedKeys(ctx, a.db, quoteIdent, func(int) string { return "?" }, tableName, pkColumns, keys)
	if err != nil {
		return nil, 0, err
	}
	return rows, targetVersion, nil
}

// syncerConfig builds the replication client's connection settings from the same DSN the adapter uses.
func (a *Adapter) syncerConfig(ctx context.Context) (replication.BinlogSyncerConfig, error) {
	if a.dsn == "" {
		return replication.BinlogSyncerConfig{}, errors.New("no connection settings")
	}
	c, err := driver.ParseDSN(a.dsn)
	if err != nil {
		return replication.BinlogSyncerConfig{}, err
	}
	host, port := c.Addr, uint16(3306)
	if h, p, ok := strings.Cut(c.Addr, ":"); ok {
		host = h
		if n, perr := strconv.ParseUint(p, 10, 16); perr == nil {
			port = uint16(n)
		}
	}
	// MariaDB speaks a different replication dialect from MySQL.
	flavor := "mysql"
	var version string
	if err := a.db.QueryRowContext(ctx, `SELECT VERSION()`).Scan(&version); err == nil && strings.Contains(strings.ToLower(version), "mariadb") {
		flavor = "mariadb"
	}
	return replication.BinlogSyncerConfig{
		ServerID: uint32(1_000_000 + rand.Intn(1_000_000_000)), // must be unique among the server's replicas
		Flavor:   flavor,
		Host:     host,
		Port:     port,
		User:     c.User,
		Password: c.Passwd,
	}, nil
}

var _ adapters.ChangeTrackingSupport = (*Adapter)(nil)

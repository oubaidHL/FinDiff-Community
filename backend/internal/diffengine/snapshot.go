// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/adapters/registry"
	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/notify"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

// EventBroadcaster pushes a newly-detected diff_event out to live clients.
// Defined here (rather than importing the ws package directly) so
// diffengine doesn't depend on the API transport layer — internal/api/ws.Hub
// satisfies this implicitly.
type EventBroadcaster interface {
	Broadcast(event store.DiffEvent)
}

type Service struct {
	store     *store.Store
	box       *crypto.Box
	telemetry *telemetry.Recorder
	notify    *notify.Dispatcher
	broadcast EventBroadcaster

	// driftMu serialises scheduled/manual drift comparisons: each loads whole
	// tables from two databases, so they must not run concurrently.
	driftMu sync.Mutex

	// scanLocks holds one lock per monitored database, see lockScan.
	scanLocks sync.Map
}

func NewService(s *store.Store, box *crypto.Box, rec *telemetry.Recorder, dispatcher *notify.Dispatcher, broadcaster EventBroadcaster) *Service {
	return &Service{store: s, box: box, telemetry: rec, notify: dispatcher, broadcast: broadcaster}
}

// SnapshotResult summarizes what happened for one monitored table, mainly so
// a manual "trigger now" API call can report something useful back.
type SnapshotResult struct {
	TableName string
	RowCount  int
	DiffCount int
	tally
	FirstEver bool
	Unchanged bool
	Error     error
}

// SnapshotDatabase connects to one monitored database, fetches every table
// flagged is_monitored in its Schema Manager mapping, and — if the table's
// content changed since the last snapshot — writes diff_events for each
// affected row. If a scan of the same database is running it waits for it first.
func (svc *Service) SnapshotDatabase(ctx context.Context, databaseID string) ([]SnapshotResult, error) {
	release, err := svc.lockScan(ctx, databaseID, true)
	if err != nil {
		return nil, err
	}
	defer release()
	return svc.snapshotDatabaseLocked(ctx, databaseID, false)
}

// SnapshotDatabaseIfIdle is SnapshotDatabase for the scheduler: it returns ErrScanRunning instead
// of queueing up behind a scan that takes longer than its interval, and it leaves out the tables
// whose own interval has not elapsed yet.
func (svc *Service) SnapshotDatabaseIfIdle(ctx context.Context, databaseID string) ([]SnapshotResult, error) {
	release, err := svc.lockScan(ctx, databaseID, false)
	if err != nil {
		return nil, err
	}
	defer release()
	return svc.snapshotDatabaseLocked(ctx, databaseID, true)
}

func (svc *Service) snapshotDatabaseLocked(ctx context.Context, databaseID string, onlyDue bool) ([]SnapshotResult, error) {
	dbCfg, err := svc.store.GetMonitoredDatabase(ctx, databaseID)
	if err != nil {
		return nil, err
	}
	if dbCfg == nil {
		return nil, fmt.Errorf("monitored database %s not found", databaseID)
	}

	connStr, err := svc.box.DecryptConnection(dbCfg.ConnectionStringEncrypted)
	if err != nil {
		return nil, fmt.Errorf("decrypting connection string: %w", err)
	}

	adapter, err := registry.Open(ctx, dbCfg.EngineType, connStr)
	if err != nil {
		svc.telemetry.Emit(ctx, "ADAPTER_CONN_FAILED", "adapters."+dbCfg.EngineType, telemetry.Error, &databaseID, err.Error(), nil)
		return nil, err
	}
	defer adapter.Close()

	mappings, err := svc.store.ListMonitoredTableMappings(ctx, databaseID)
	if err != nil {
		return nil, err
	}
	if onlyDue {
		lastScans, err := svc.store.LastScanTimes(ctx, databaseID)
		if err != nil {
			return nil, err
		}
		mappings = dueTables(mappings, dbCfg.SnapshotIntervalSeconds, lastScans, time.Now())
	}
	if len(mappings) == 0 {
		return []SnapshotResult{}, nil
	}

	metadata, err := adapter.GetMetadata(ctx)
	if err != nil {
		svc.telemetry.Emit(ctx, "ADAPTER_CONN_FAILED", "adapters."+dbCfg.EngineType, telemetry.Error, &databaseID, err.Error(), nil)
		return nil, err
	}
	// Structure changes are tracked on the same metadata pass: no extra query.
	svc.trackSchema(ctx, dbCfg, metadata)

	metaByName := adapters.Readable(metadata)

	results := make([]SnapshotResult, 0, len(mappings))
	for _, mapping := range mappings {
		started := time.Now().UTC()
		svc.readingTable(ctx, databaseID, mapping.RawTableName)
		result := svc.snapshotTable(ctx, adapter, dbCfg, mapping, metaByName)
		finished := time.Now().UTC()

		errMsg := ""
		if result.Error != nil {
			errMsg = result.Error.Error()
		}
		run := store.ScanRun{
			DatabaseID:   databaseID,
			TableName:    mapping.RawTableName,
			Strategy:     mapping.ScanStrategy,
			RowsScanned:  int64(result.RowCount),
			DiffCount:    result.DiffCount,
			DurationMs:   finished.Sub(started).Milliseconds(),
			ErrorMessage: errMsg,
			StartedAt:    started,
			FinishedAt:   finished,
		}
		// A scan stopped by its time limit is still recorded, or it would leave no trace.
		if err := svc.store.InsertScanRun(context.WithoutCancel(ctx), run); err != nil {
			svc.telemetry.Emit(ctx, "SCAN_RUN_RECORD_FAILED", "diffengine", telemetry.Warn, &databaseID, err.Error(), nil)
		}

		if result.Rebaselined > 0 {
			// Say so, rather than silently dropping rows from the history: this is the
			// one place an operator can see that a schema change was absorbed.
			svc.telemetry.Emit(ctx, "SNAPSHOT_REBASELINED", "diffengine", telemetry.Info, &databaseID,
				fmt.Sprintf("%s: %d row(s) re-baselined after a column was added, dropped, or switched on or off in Schema Manager; no other value changed, so no UPDATE events were created", mapping.RawTableName, result.Rebaselined),
				map[string]interface{}{"table": mapping.RawTableName, "rows": result.Rebaselined})
		}

		results = append(results, result)
	}
	svc.maintainChangeFeed(ctx, adapter, databaseID)
	return results, nil
}

// isChangeFeedStrategy reports the strategies backed by a database change feed whose baseline
// cursor is a feed position (PostgreSQL logical decoding, MySQL binary log).
func isChangeFeedStrategy(s string) bool { return s == "pg_logical" || s == "mysql_binlog" }

func changeFeedRequirements(s string) string {
	if s == "mysql_binlog" {
		return "needs log_bin on, binlog_format=ROW, and a login with REPLICATION SLAVE and REPLICATION CLIENT"
	}
	return "needs wal_level=logical, a slot named after the database, and a table whose replica identity is not NOTHING"
}

// slotLagWarnBytes is how much held-back write-ahead log is worth a warning.
const slotLagWarnBytes = 1 << 30

// maintainChangeFeed confirms the change feed up to the position every pg_logical table of this
// database has safely passed (releasing the server's write-ahead log), and warns when the slot is
// holding back a lot of it. A table without a baseline yet blocks confirmation, because confirming
// past its scan start would drop changes it still needs.
func (svc *Service) maintainChangeFeed(ctx context.Context, adapter adapters.DBAdapter, databaseID string) {
	slot, ok := adapter.(adapters.ChangeFeedSlot)
	if !ok {
		return
	}
	mappings, err := svc.store.ListMonitoredTableMappings(ctx, databaseID)
	if err != nil {
		return
	}
	var minCursor int64 = -1
	cdcTables := 0
	for _, m := range mappings {
		if m.ScanStrategy != "pg_logical" {
			continue
		}
		cdcTables++
		v, perr := strconv.ParseInt(m.IncrementalCursor, 10, 64)
		if perr != nil || v <= 0 {
			minCursor = -2 // a table is still waiting for its baseline
			break
		}
		if minCursor == -1 || v < minCursor {
			minCursor = v
		}
	}
	if cdcTables == 0 {
		return
	}
	if minCursor > 0 {
		if err := slot.AdvanceChangeFeed(ctx, minCursor); err != nil {
			svc.telemetry.Emit(ctx, "CDC_SLOT_ADVANCE_FAILED", "diffengine", telemetry.Warn, &databaseID,
				"could not confirm the change feed, so the server keeps its write-ahead log: "+err.Error(), nil)
		}
	}
	if lag, err := slot.ChangeFeedLagBytes(ctx); err == nil && lag > slotLagWarnBytes {
		svc.telemetry.Emit(ctx, "CDC_SLOT_LAG", "diffengine", telemetry.Warn, &databaseID,
			fmt.Sprintf("the change feed slot is holding back %d MB of write-ahead log on the source server; if FinDiff is not going to keep reading it, ask your DBA to drop the slot or the disk will fill up", lag>>20),
			map[string]interface{}{"lag_bytes": lag})
	}
}

// ScanTimeout ends a scan that hangs. It must be longer than any honest scan: a table that cannot
// be read to its end in this time never gets its deleted rows reported.
const ScanTimeout = time.Hour

// scanPageSize bounds how many rows are held in memory at once during a
// streaming scan — the whole point of Tier 1: this cost is constant whether
// the table has 5,000 rows or 5 billion.
var scanPageSize = 5000 // a variable only so that tests can make the pages small

func (svc *Service) snapshotTable(ctx context.Context, adapter adapters.DBAdapter, dbCfg *store.MonitoredDatabase, mapping store.TableMapping, metaByName map[string]adapters.TableMetadata) (result SnapshotResult) {
	databaseID := dbCfg.ID
	result = SnapshotResult{TableName: mapping.RawTableName}
	defer func() { svc.reportUnsure(ctx, databaseID, mapping.RawTableName, result.Unsure) }()

	tableMeta, ok := metaByName[mapping.RawTableName]
	if !ok {
		result.Error = adapters.ErrUnknownTable(mapping.RawTableName)
		svc.telemetry.Emit(ctx, "SNAPSHOT_FAILED", "diffengine", telemetry.Warn, &databaseID, result.Error.Error(), map[string]interface{}{"table": mapping.RawTableName})
		return result
	}
	var pkColumns []string
	var allColumns []string
	if ok {
		pkColumns = common.PrimaryKeyColumns(tableMeta.Columns)
		for _, c := range tableMeta.Columns {
			allColumns = append(allColumns, c.ColumnName)
		}
	}

	ignored, err := svc.ignoredColumns(ctx, mapping.ID, pkColumns)
	if err != nil {
		result.Error = err
		return result
	}
	mapping.IgnoredColumns = ignored
	allColumns = slices.DeleteFunc(allColumns, func(c string) bool { return ignored[c] })

	// A row's identity can only be proven across scans via a declared
	// primary key (see common.RowKey) — without one, keyset pagination has
	// nothing to seek on either. These tables fall back to the original
	// whole-table comparison, which is only safe because a table with no
	// PK is expected to stay small (e.g. an audit log) — see README.
	if len(pkColumns) == 0 {
		return svc.snapshotTableNoPK(ctx, adapter, dbCfg, mapping)
	}

	previous, err := svc.store.GetLatestSnapshot(ctx, databaseID, mapping.RawTableName)
	if err != nil {
		result.Error = err
		return result
	}

	if previous != nil && previous.ChecksumHash == store.CopyFirst {
		// It had no key and its first copy was never finished: there is nothing to compare with.
		if err := inPortions(func(limit int) (int64, error) { return svc.store.DropCopy(ctx, previous.ID, limit) }); err != nil {
			result.Error = err
			return result
		}
		previous = nil
	}
	if previous != nil {
		dropped, err := svc.dropRoundedKeys(ctx, adapter, mapping, pkColumns, previous)
		if err != nil {
			result.Error = err
			return result
		}
		if dropped {
			previous = nil
		}
	}
	needsFullReconcile := mapping.RunsSinceReconcile >= mapping.FullReconcileEveryNRuns
	if previous != nil {
		fullPass, reported, err := svc.adoptCopy(ctx, adapter, dbCfg, mapping, pkColumns, previous)
		defer func() {
			result.DiffCount += reported
			result.Unchanged = result.Unchanged && reported == 0
		}()
		if err != nil {
			result.Error = err
			return result
		}
		needsFullReconcile = needsFullReconcile || fullPass
	}
	partly, err := svc.partlyRead(ctx, dbCfg.EngineType, mapping, tableMeta.Columns, previous)
	if err != nil {
		result.Error = err
		return result
	}
	needsFullReconcile = needsFullReconcile || partly != nil

	// Every stored row must hold the columns that count now. A scan that reads only the changed
	// rows cannot see to that, so after a change of columns the whole table is read once.
	columnsChanged, err := svc.columnsChanged(ctx, mapping.ID, allColumns)
	if err != nil {
		result.Error = err
		return result
	}
	needsFullReconcile = needsFullReconcile || columnsChanged

	// The server-side checksum reads the whole table: exactly what a change feed exists to avoid,
	// and wasted when there is nothing to compare it with and only the changed rows will be read.
	var fastRowCount *int64
	var fastChecksum *string
	partialNext := mapping.ScanStrategy != "full" && previous != nil && !needsFullReconcile && previous.FastChecksum == nil
	if !partialNext && !(isChangeFeedStrategy(mapping.ScanStrategy) && mapping.IncrementalCursor != "") {
		fastRowCount, fastChecksum = svc.tryFastChecksum(ctx, adapter, dbCfg, mapping.RawTableName, allColumns)
	}

	if previous != nil && !needsFullReconcile && fastChecksumMatches(previous, fastRowCount, fastChecksum) {
		result.Unchanged = true
		result.RowCount = int(*fastRowCount)
		newSnapshotID := store.NewID()
		if err := svc.store.CreateSnapshot(ctx, newSnapshotID, databaseID, mapping.RawTableName, previous.ChecksumHash, fastRowCount, fastChecksum); err != nil {
			result.Error = err
		}
		// This run counts toward the periodic full pass too. A scan of the changed rows cannot see
		// deletes, and a checksum can be the same for other content: on a table that then stays
		// quiet the change would otherwise never be reported.
		if err := svc.store.UpdateIncrementalScanState(ctx, mapping, mapping.IncrementalCursor, mapping.RunsSinceReconcile+1); err != nil && result.Error == nil {
			result.Error = err
		}
		return result
	}

	// Tier 2: a table configured with a watermark column only needs its
	// changed rows fetched, not the whole table — as long as this run
	// doesn't owe a periodic full reconciliation pass (watermark alone
	// can't see deletes, or any change that doesn't touch the watermark
	// column, so one has to run occasionally regardless of strategy).
	if mapping.ScanStrategy == "watermark" && mapping.WatermarkColumn != "" && previous != nil && !needsFullReconcile {
		return svc.snapshotTableWatermark(ctx, adapter, dbCfg, mapping, pkColumns, previous)
	}

	// Tier 3 (Oracle): ORA_ROWSCN gives incremental scanning without
	// requiring the source schema to maintain any watermark column at all
	// — every Oracle table already tracks this. Same reconciliation
	// cadence rules as Tier 2 apply, since a changed block's other rows
	// aren't necessarily deletions and deletes still need a full pass.
	if mapping.ScanStrategy == "oracle_scn" && previous != nil && !needsFullReconcile {
		if scnAdapter, ok := adapter.(adapters.SCNIncrementalSupport); ok {
			return svc.snapshotTableOracleSCN(ctx, scnAdapter, dbCfg, mapping, pkColumns, previous)
		}
		svc.telemetry.Emit(ctx, "SCAN_STRATEGY_UNSUPPORTED", "diffengine", telemetry.Warn, &databaseID,
			fmt.Sprintf("table %s is configured for oracle_scn scanning but its adapter doesn't support it — falling back to a full scan", mapping.RawTableName),
			map[string]interface{}{"table": mapping.RawTableName})
	}

	// Tier 3 (MSSQL): Change Tracking reports exactly which rows changed
	// — including true deletes — so unlike the other two incremental
	// strategies, this one CAN run delete-detection every time, not just
	// on the periodic reconciliation pass. An expired version (the gap
	// since the last run exceeds the table's retention window) falls
	// through to a full scan for that one run rather than failing.
	if mapping.ScanStrategy == "mssql_change_tracking" && previous != nil && !needsFullReconcile {
		if ctAdapter, ok := adapter.(adapters.ChangeTrackingSupport); ok {
			ctResult := svc.snapshotTableChangeTracking(ctx, ctAdapter, dbCfg, mapping, pkColumns, previous)
			if !errors.Is(ctResult.Error, adapters.ErrChangeTrackingVersionExpired) {
				return ctResult
			}
			svc.telemetry.Emit(ctx, "CHANGE_TRACKING_VERSION_EXPIRED", "diffengine", telemetry.Warn, &databaseID,
				fmt.Sprintf("change tracking version expired for %s — running a full scan instead", mapping.RawTableName),
				map[string]interface{}{"table": mapping.RawTableName})
		} else {
			svc.telemetry.Emit(ctx, "SCAN_STRATEGY_UNSUPPORTED", "diffengine", telemetry.Warn, &databaseID,
				fmt.Sprintf("table %s is configured for mssql_change_tracking scanning but its adapter doesn't support it — falling back to a full scan", mapping.RawTableName),
				map[string]interface{}{"table": mapping.RawTableName})
		}
	}

	// Tier 4 (PostgreSQL): logical decoding names exactly which rows changed, deletes included.
	// It needs a baseline (a cursor from an earlier full scan) and falls back to a full scan,
	// loudly, whenever the feed cannot be trusted (no slot, wrong wal_level, truncate, backlog).
	if isChangeFeedStrategy(mapping.ScanStrategy) && previous != nil && !needsFullReconcile && mapping.IncrementalCursor != "" {
		if ctAdapter, ok := adapter.(adapters.ChangeTrackingSupport); ok {
			if supported, _ := ctAdapter.SupportsChangeTracking(ctx, mapping.RawTableName); supported {
				cdcResult := svc.snapshotTableChangeTracking(ctx, ctAdapter, dbCfg, mapping, pkColumns, previous)
				if !errors.Is(cdcResult.Error, adapters.ErrChangeTrackingVersionExpired) {
					return cdcResult
				}
				svc.telemetry.Emit(ctx, "CDC_FEED_FALLBACK", "diffengine", telemetry.Warn, &databaseID,
					fmt.Sprintf("the change feed cannot be used for %s this run (%v): running a full scan instead", mapping.RawTableName, cdcResult.Error),
					map[string]interface{}{"table": mapping.RawTableName})
			} else {
				svc.telemetry.Emit(ctx, "CDC_FEED_FALLBACK", "diffengine", telemetry.Warn, &databaseID,
					fmt.Sprintf("table %s is set to the %s strategy but the change feed is not available (%s): running a full scan instead", mapping.RawTableName, mapping.ScanStrategy, changeFeedRequirements(mapping.ScanStrategy)),
					map[string]interface{}{"table": mapping.RawTableName})
			}
		}
	}

	// An incremental strategy resumes from where the table stood BEFORE the full scan starts, so
	// changes made while it runs are read again afterwards instead of lost.
	resumeAt := svc.resumePosition(ctx, adapter, mapping, databaseID)

	result = svc.snapshotTableStreaming(ctx, adapter, dbCfg, mapping, pkColumns, allColumns, previous, partly, fastRowCount, fastChecksum)
	if result.Error != nil {
		return result // the pass is not done: the old position and the counter stay as they are
	}
	// The pass is complete, so what follows is written down even when the time is over just now.
	ctx = context.WithoutCancel(ctx)
	if err := svc.rememberColumns(ctx, mapping.ID, allColumns); err != nil {
		result.Error = err
		return result
	}
	if err := svc.store.UpdateIncrementalScanState(ctx, mapping, resumeAt, 0); err != nil {
		result.Error = err
	}
	return result
}

// watermarkFetchCap bounds a single incremental fetch. Tier 2 exists for
// tables where the delta between runs is small relative to table size — if
// a fetch hits this cap there were at least this many changed rows since
// the last run, which is unexpected enough to warrant falling back to a
// full reconciliation scan next run rather than risking an incomplete
// picture of the delta.
const watermarkFetchCap = 200000

// snapshotTableWatermark fetches only rows newer than the table's stored
// incremental_cursor (WHERE watermark_column > cursor), so a multi-terabyte
// table with a handful of changes per interval costs a handful of rows to
// scan, not the whole table. It deliberately never runs delete-detection
// (store.ListStaleRowStates would misreport every row this run didn't touch
// — which is most of the table — as deleted); catching deletes is exactly
// what the periodic full-reconciliation pass in snapshotTable is for.
func (svc *Service) snapshotTableWatermark(ctx context.Context, adapter adapters.DBAdapter, dbCfg *store.MonitoredDatabase, mapping store.TableMapping, pkColumns []string, previous *store.Snapshot) (result SnapshotResult) {
	databaseID := dbCfg.ID
	engineType := dbCfg.EngineType
	result = SnapshotResult{TableName: mapping.RawTableName}
	newSnapshotID := store.NewID()
	rec := svc.newRecorder(dbCfg, mapping, newSnapshotID, previous)
	defer func() { result.DiffCount = rec.announce(ctx) }()
	rounded := roundingOf(ctx, adapter, mapping.RawTableName)

	var after map[string]interface{}
	if mapping.IncrementalCursor != "" {
		after = map[string]interface{}{mapping.WatermarkColumn: mapping.IncrementalCursor}
	}

	page, err := adapter.FetchTableRowsPage(ctx, mapping.RawTableName, []string{mapping.WatermarkColumn}, after, watermarkFetchCap)
	if err != nil {
		svc.telemetry.Emit(ctx, "SNAPSHOT_FAILED", "adapters."+engineType, telemetry.Error, &databaseID, err.Error(), map[string]interface{}{"table": mapping.RawTableName, "scan_strategy": "watermark"})
		result.Error = err
		return result
	}

	runsSinceReconcile := mapping.RunsSinceReconcile + 1
	if len(page) >= watermarkFetchCap {
		svc.telemetry.Emit(ctx, "WATERMARK_DELTA_CAPPED", "diffengine", telemetry.Warn, &databaseID,
			fmt.Sprintf("watermark scan for %s hit the %d-row fetch cap — forcing a full reconciliation next run", mapping.RawTableName, watermarkFetchCap),
			map[string]interface{}{"table": mapping.RawTableName})
		runsSinceReconcile = mapping.FullReconcileEveryNRuns // force reconcile next run
	}

	result.RowCount = len(page)
	newCursor := mapping.IncrementalCursor

	if len(page) > 0 {
		pageRows, live, keys := preparePage(page, pkColumns, mapping.IgnoredColumns)

		previousStates, err := svc.store.GetRowStatesByKeys(ctx, databaseID, mapping.RawTableName, keys)
		if err != nil {
			result.Error = err
			return result
		}
		accepted, err := acceptRounded(rounded, live, pageRows, previousStates, pkColumns)
		if err != nil {
			result.Error = err
			return result
		}
		result.add(accepted)
		diffs, absorbed := diffPageTracked(pageRows, live, previousStates, pkColumns)
		result.add(absorbed)

		if err := rec.save(ctx, pageRows, nil, diffs); err != nil {
			result.Error = err
			return result
		}

		// The newest value read. Empty ones are no position, and some engines sort them last.
		for i := len(page) - 1; i >= 0; i-- {
			if v := page[i][mapping.WatermarkColumn]; v != nil {
				newCursor = common.CursorText(v)
				break
			}
		}
	}

	if err := svc.store.UpdateIncrementalScanState(ctx, mapping, newCursor, runsSinceReconcile); err != nil {
		result.Error = err
		return result
	}

	// checksum_hash can't be recomputed from a partial delta: it is carried forward until the next
	// full pass. No in-database checksum is stored either: a scan like this one cannot tell whether
	// the changes it read are all there are, and a checksum on record says exactly that.
	if err := svc.store.CreateSnapshot(ctx, newSnapshotID, databaseID, mapping.RawTableName, hashAfter(previous, result.RowCount), nil, nil); err != nil {
		result.Error = err
		return result
	}

	result.Unchanged = len(rec.events) == 0
	return result
}

// hashAfter is the table hash to keep after a scan of the changed rows: the one of the last whole
// read. Only "the table is empty" must not stay when rows were read: adoptKeyedRows relies on it.
func hashAfter(previous *store.Snapshot, rowsRead int) string {
	if rowsRead > 0 && previous.ChecksumHash == common.TableHash(nil) {
		return "no longer empty"
	}
	return previous.ChecksumHash
}

// preparePage turns the rows of a page into what is stored of them, their exact values and their keys.
func preparePage(page []map[string]interface{}, pkColumns []string, ignored map[string]bool) (rows []store.SnapshotRow, live []*liveRow, keys []string) {
	rows, live, keys = make([]store.SnapshotRow, len(page)), liveRows(page, ignored), make([]string, len(page))
	for i, l := range live {
		keys[i] = common.RowKey(pkColumns, l.whole)
		rows[i] = store.SnapshotRow{RowKey: keys[i], RowHash: l.hash, RowDataJSON: rowJSON(l.row)}
	}
	return rows, live, keys
}

// tryFastChecksum computes the in-database checksum fast-path, treating any
// failure (including ErrChecksumNotSupported) as "skip the optimization"
// rather than a hard error — it's never required for correctness, only for
// speed, so nothing about the snapshot should fail because of it.
func (svc *Service) tryFastChecksum(ctx context.Context, adapter adapters.DBAdapter, dbCfg *store.MonitoredDatabase, tableName string, columns []string) (*int64, *string) {
	rc, cs, err := adapter.TableChecksum(ctx, tableName, columns)
	if err != nil {
		if err != adapters.ErrChecksumNotSupported {
			svc.telemetry.Emit(ctx, "CHECKSUM_FAST_PATH_FAILED", "adapters."+dbCfg.EngineType, telemetry.Warn, &dbCfg.ID, err.Error(), map[string]interface{}{"table": tableName})
		}
		return nil, nil
	}
	return &rc, &cs
}

func fastChecksumMatches(previous *store.Snapshot, rowCount *int64, checksum *string) bool {
	if rowCount == nil || checksum == nil || previous.FastChecksum == nil || previous.FastRowCount == nil {
		return false
	}
	return *previous.FastChecksum == *checksum && *previous.FastRowCount == *rowCount
}

// snapshotTableStreaming pages through the source table via keyset
// pagination, diffing each page against its previously known state
// (current_row_state) and upserting that state as it goes — memory use is
// bounded by scanPageSize regardless of table size. Deletes are detected
// once, after every page has been scanned, as rows whose state wasn't
// touched by this run (see store.ListStaleRowStates); doing this only after
// a full, error-free pass is what makes the staleness check safe — a scan
// that fails partway must never reach it, or untouched-because-not-yet-seen
// rows would be misreported as deleted.
func (svc *Service) snapshotTableStreaming(ctx context.Context, adapter adapters.DBAdapter, dbCfg *store.MonitoredDatabase, mapping store.TableMapping, pkColumns, allColumns []string, previous *store.Snapshot, partly *partCopy, fastRowCount *int64, fastChecksum *string) (result SnapshotResult) {
	databaseID := dbCfg.ID
	engineType := dbCfg.EngineType
	result = SnapshotResult{TableName: mapping.RawTableName}
	newSnapshotID := store.NewID()
	rec := svc.newRecorder(dbCfg, mapping, newSnapshotID, previous)
	defer func() { result.DiffCount = rec.announce(ctx) }()
	rounded := roundingOf(ctx, adapter, mapping.RawTableName)
	completed := 0
	defer func() { svc.reportPartlyRead(ctx, databaseID, mapping.RawTableName, completed) }()
	if partly != nil {
		partly.snapshotID = newSnapshotID
	}
	neverRead := false
	if previous == nil {
		var err error
		if neverRead, err = svc.store.HasLegacyRowStates(ctx, databaseID, mapping.RawTableName); err != nil {
			result.Error = err
			return result
		}
	}
	whole, err := svc.newWholeRead(ctx, adapter, databaseID, mapping, newSnapshotID, fastRowCount)
	if err != nil {
		svc.telemetry.Emit(ctx, "SNAPSHOT_FAILED", "adapters."+engineType, telemetry.Error, &databaseID, err.Error(), map[string]interface{}{"table": mapping.RawTableName})
		result.Error = err
		return result
	}

	var after map[string]interface{}
	var rowHashes []string
	rowCount := 0

	take := func(page []map[string]interface{}) error {
		pageRows, live, keys := preparePage(page, pkColumns, mapping.IgnoredColumns)
		for _, l := range live {
			rowHashes = append(rowHashes, l.hash)
		}
		previousStates, err := svc.store.GetRowStatesByKeys(ctx, databaseID, mapping.RawTableName, keys)
		if err != nil {
			return err
		}
		accepted, err := acceptRounded(rounded, live, pageRows, previousStates, pkColumns)
		if err != nil {
			return err
		}
		result.add(accepted)
		pageDiffs, absorbed := diffPageTracked(pageRows, live, previousStates, pkColumns)
		result.add(absorbed)
		if err := partly.look(ctx, keys); err != nil {
			return err
		}
		pageDiffs, unread := partly.withoutUnread(pageDiffs)
		if err := rec.save(ctx, pageRows, nil, pageDiffs); err != nil {
			return err
		}
		completed += unread
		return nil
	}

	noPages := false
	for {
		page, err := adapter.FetchTableRowsPage(ctx, mapping.RawTableName, pkColumns, after, scanPageSize)
		if noPages = errors.Is(err, common.ErrKeyNotPageable); noPages {
			break
		}
		if err != nil {
			svc.telemetry.Emit(ctx, "SNAPSHOT_FAILED", "adapters."+engineType, telemetry.Error, &databaseID, err.Error(), map[string]interface{}{"table": mapping.RawTableName})
			result.Error = err
			return result
		}
		svc.stillReading(databaseID)
		if len(page) == 0 {
			break
		}

		rowCount += len(page)
		if err := take(page); err != nil {
			result.Error = err
			return result
		}

		last := page[len(page)-1]
		nextAfter := make(map[string]interface{}, len(pkColumns))
		for _, c := range pkColumns {
			nextAfter[c] = last[c]
		}
		after = nextAfter

		if len(page) < scanPageSize || whole.goesInCircles(rowCount) {
			break
		}
	}
	rowCount, err = whole.complete(ctx, noPages, rowCount, take, func(row map[string]interface{}) string { return common.RowKey(pkColumns, row) })
	if err != nil {
		svc.telemetry.Emit(ctx, "SNAPSHOT_FAILED", "adapters."+engineType, telemetry.Error, &databaseID, mapping.RawTableName+": "+err.Error(), map[string]interface{}{"table": mapping.RawTableName})
		result.Error = err
		return result
	}
	result.RowCount = rowCount

	for {
		stale, err := svc.store.ListStaleRowStates(ctx, databaseID, mapping.RawTableName, newSnapshotID, copyPortion)
		if err != nil {
			result.Error = err
			return result
		}
		if len(stale) == 0 {
			break
		}
		deletedKeys := make([]string, len(stale))
		deletes := make([]RowDiff, len(stale))
		for i, st := range stale {
			deletes[i] = RowDiff{RowKey: st.RowKey, ChangeType: "DELETE", OldValuesJSON: st.RowDataJSON}
			deletedKeys[i] = st.RowKey
		}
		if err := rec.save(ctx, nil, deletedKeys, deletes); err != nil {
			result.Error = err
			return result
		}
	}

	// The checksum was taken before the rows were read. It is only trusted when nothing moved
	// meanwhile: otherwise it can belong to a value that was never read, and that value coming
	// back would look like "unchanged". (A row that changed and changed back in between is left for
	// the periodic full pass.)
	if fastChecksum != nil {
		if len(rec.events) > 0 || int(*fastRowCount) != rowCount {
			fastChecksum = nil
		} else if n, sum := svc.tryFastChecksum(ctx, adapter, dbCfg, mapping.RawTableName, allColumns); sum == nil || *sum != *fastChecksum || *n != *fastRowCount {
			fastChecksum = nil
		}
	}
	tableHash := common.TableHashFromRowHashes(rowHashes)
	if err := svc.store.CreateSnapshot(ctx, newSnapshotID, databaseID, mapping.RawTableName, tableHash, fastRowCount, fastChecksum); err != nil {
		result.Error = err
		return result
	}

	if partly != nil {
		if err := svc.partlyReadDone(ctx, mapping); err != nil {
			result.Error = err
			return result
		}
	}

	if neverRead {
		svc.reportNeverRead(ctx, databaseID, mapping.RawTableName, rowCount)
	}
	if previous == nil {
		result.FirstEver = true
		return result
	}
	result.Unchanged = len(rec.events) == 0
	return result
}

// snapshotTableOracleSCN mirrors snapshotTableWatermark but drives the fetch
// from Oracle's own ORA_ROWSCN rather than a schema-provided watermark
// column — see adapters.SCNIncrementalSupport. Like the watermark path, it
// never runs delete-detection (a changed block's other rows aren't
// deletions, and true deletes still require a full pass), and the same
// fetch cap forces an early reconciliation if a single interval's changes
// are unexpectedly large.
func (svc *Service) snapshotTableOracleSCN(ctx context.Context, adapter adapters.SCNIncrementalSupport, dbCfg *store.MonitoredDatabase, mapping store.TableMapping, pkColumns []string, previous *store.Snapshot) (result SnapshotResult) {
	databaseID := dbCfg.ID
	result = SnapshotResult{TableName: mapping.RawTableName}
	newSnapshotID := store.NewID()
	rec := svc.newRecorder(dbCfg, mapping, newSnapshotID, previous)
	defer func() { result.DiffCount = rec.announce(ctx) }()

	var sinceSCN int64
	if mapping.IncrementalCursor != "" {
		if v, err := strconv.ParseInt(mapping.IncrementalCursor, 10, 64); err == nil {
			sinceSCN = v
		}
	}

	page, maxSeenSCN, err := adapter.FetchRowsChangedSinceSCN(ctx, mapping.RawTableName, sinceSCN, watermarkFetchCap)
	if err != nil {
		svc.telemetry.Emit(ctx, "SNAPSHOT_FAILED", "adapters.oracle", telemetry.Error, &databaseID, err.Error(), map[string]interface{}{"table": mapping.RawTableName, "scan_strategy": "oracle_scn"})
		result.Error = err
		return result
	}

	runsSinceReconcile := mapping.RunsSinceReconcile + 1
	if len(page) >= watermarkFetchCap {
		svc.telemetry.Emit(ctx, "WATERMARK_DELTA_CAPPED", "diffengine", telemetry.Warn, &databaseID,
			fmt.Sprintf("ORA_ROWSCN scan for %s hit the %d-row fetch cap — forcing a full reconciliation next run", mapping.RawTableName, watermarkFetchCap),
			map[string]interface{}{"table": mapping.RawTableName})
		runsSinceReconcile = mapping.FullReconcileEveryNRuns
	}

	result.RowCount = len(page)
	newCursor := mapping.IncrementalCursor

	if len(page) > 0 {
		pageRows, live, keys := preparePage(page, pkColumns, mapping.IgnoredColumns)

		previousStates, err := svc.store.GetRowStatesByKeys(ctx, databaseID, mapping.RawTableName, keys)
		if err != nil {
			result.Error = err
			return result
		}
		diffs, absorbed := diffPageTracked(pageRows, live, previousStates, pkColumns)
		result.add(absorbed)

		if err := rec.save(ctx, pageRows, nil, diffs); err != nil {
			result.Error = err
			return result
		}

		if maxSeenSCN > sinceSCN {
			newCursor = strconv.FormatInt(maxSeenSCN, 10)
		}
	}

	if err := svc.store.UpdateIncrementalScanState(ctx, mapping, newCursor, runsSinceReconcile); err != nil {
		result.Error = err
		return result
	}

	if err := svc.store.CreateSnapshot(ctx, newSnapshotID, databaseID, mapping.RawTableName, hashAfter(previous, result.RowCount), nil, nil); err != nil {
		result.Error = err
		return result
	}

	result.Unchanged = len(rec.events) == 0
	return result
}

// snapshotTableChangeTracking uses MSSQL's native Change Tracking feed
// (adapters.ChangeTrackingSupport), which — unlike the watermark and
// Oracle SCN strategies — reports true deletes directly. That means this
// path runs delete-detection on every incremental run, not only during the
// periodic full reconciliation.
func (svc *Service) snapshotTableChangeTracking(ctx context.Context, adapter adapters.ChangeTrackingSupport, dbCfg *store.MonitoredDatabase, mapping store.TableMapping, pkColumns []string, previous *store.Snapshot) (result SnapshotResult) {
	databaseID := dbCfg.ID
	result = SnapshotResult{TableName: mapping.RawTableName}
	newSnapshotID := store.NewID()
	rec := svc.newRecorder(dbCfg, mapping, newSnapshotID, previous)
	defer func() { result.DiffCount = rec.announce(ctx) }()

	var sinceVersion int64
	if mapping.IncrementalCursor != "" {
		if v, err := strconv.ParseInt(mapping.IncrementalCursor, 10, 64); err == nil {
			sinceVersion = v
		}
	}

	changed, maxVersion, err := adapter.FetchRowsChangedSinceVersion(ctx, mapping.RawTableName, pkColumns, sinceVersion)
	if err != nil {
		if !errors.Is(err, adapters.ErrChangeTrackingVersionExpired) {
			svc.telemetry.Emit(ctx, "SNAPSHOT_FAILED", "adapters."+dbCfg.EngineType, telemetry.Error, &databaseID, err.Error(), map[string]interface{}{"table": mapping.RawTableName, "scan_strategy": mapping.ScanStrategy})
		}
		result.Error = err
		return result
	}

	result.RowCount = len(changed)
	runsSinceReconcile := mapping.RunsSinceReconcile + 1
	newCursor := mapping.IncrementalCursor
	if maxVersion > sinceVersion {
		newCursor = strconv.FormatInt(maxVersion, 10)
	}

	keys := make([]string, len(changed))
	var changedRows []store.SnapshotRow
	var live []*liveRow
	for i, cr := range changed {
		keys[i] = common.RowKey(pkColumns, cr.PrimaryKey)
		if !cr.Deleted {
			l := liveRows([]map[string]interface{}{cr.Data}, mapping.IgnoredColumns)[0]
			live = append(live, l)
			changedRows = append(changedRows, store.SnapshotRow{RowKey: keys[i], RowHash: l.hash, RowDataJSON: rowJSON(l.row)})
		}
	}

	previousStates, err := svc.store.GetRowStatesByKeys(ctx, databaseID, mapping.RawTableName, keys)
	if err != nil {
		result.Error = err
		return result
	}

	accepted, err := acceptRounded(roundingOf(ctx, adapter, mapping.RawTableName), live, changedRows, previousStates, pkColumns)
	if err != nil {
		result.Error = err
		return result
	}
	result.add(accepted)
	// Rows with other columns than before: a column was added after this scan read the table's
	// structure. The next scan sees it and reads the whole table.
	allDiffs, absorbed := diffPageTracked(changedRows, live, previousStates, pkColumns)
	result.add(absorbed)

	var deletedKeys []string
	for i, cr := range changed {
		if st, ok := previousStates[keys[i]]; ok && cr.Deleted {
			allDiffs = append(allDiffs, RowDiff{RowKey: keys[i], ChangeType: "DELETE", OldValuesJSON: st.RowDataJSON})
			deletedKeys = append(deletedKeys, keys[i])
		}
	}

	if err := rec.save(ctx, changedRows, deletedKeys, allDiffs); err != nil {
		result.Error = err
		return result
	}

	if err := svc.store.UpdateIncrementalScanState(ctx, mapping, newCursor, runsSinceReconcile); err != nil {
		result.Error = err
		return result
	}
	if err := svc.store.CreateSnapshot(ctx, newSnapshotID, databaseID, mapping.RawTableName, hashAfter(previous, result.RowCount), nil, nil); err != nil {
		result.Error = err
		return result
	}

	result.Unchanged = len(rec.events) == 0
	return result
}

func (svc *Service) loadColumnLabels(ctx context.Context, tableMappingID string) map[string]string {
	cols, err := svc.store.ListColumnMappings(ctx, tableMappingID)
	if err != nil {
		return nil
	}
	labels := make(map[string]string, len(cols))
	for _, c := range cols {
		if c.BusinessLabel != "" {
			labels[c.RawColumnName] = c.BusinessLabel
		}
	}
	return labels
}

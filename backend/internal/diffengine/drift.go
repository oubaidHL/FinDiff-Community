// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/adapters/registry"
	"github.com/networkini/findiff/backend/internal/store"
)

type TableDrift struct {
	TableName string
	Error     string
	Rows      []RowDiff
	// OnlyMonitoredIn is "A" or "B" for a table that exists in both databases but is monitored in
	// one of them only. It was not compared.
	OnlyMonitoredIn string
}

// liveTable is one monitored table's current content, or why it could not be read.
type liveTable struct {
	rows    []map[string]interface{}
	key     []string // its primary key, by which rows are found
	columns []string
	ignored map[string]bool // columns switched off in Schema Manager
	err     error
}

// snapshotRows prepares the rows for DiffRows: found by key, and without the ignored columns.
func (t liveTable) snapshotRows(key []string, ignored map[string]bool) ([]store.SnapshotRow, error) {
	out := make([]store.SnapshotRow, 0, len(t.rows))
	for _, row := range t.rows {
		data := withoutColumns(row, ignored)
		dataJSON, err := json.Marshal(common.NormalizeRow(data))
		if err != nil {
			return nil, err
		}
		rowKey := common.RowKey(key, row) // may use a column that is switched off on the other side
		if len(key) == 0 {
			rowKey = common.RowKey(nil, data)
		}
		out = append(out, store.SnapshotRow{RowKey: rowKey, RowHash: common.RowHash(data), RowDataJSON: string(dataJSON)})
	}
	return out, nil
}

// CompareDatabases runs live queries against two monitored databases, one after
// the other, and diffs every table monitored in both — the spec's cross-environment
// Drift Comparator. Reuses DiffRows: "only in B" reads as an INSERT, "only in A"
// as a DELETE, and "differs" as an UPDATE, which map naturally onto
// "missing configuration rows" and "conflicting parameter values". A table that
// was not compared is part of the result too and says why (Error or
// OnlyMonitoredIn): leaving it out would read as "no differences".
func (svc *Service) CompareDatabases(ctx context.Context, databaseAID, databaseBID string) ([]TableDrift, error) {
	a, err := svc.loadLiveDatabase(ctx, databaseAID)
	if err != nil {
		return nil, fmt.Errorf("reading database A: %w", err)
	}
	b, err := svc.loadLiveDatabase(ctx, databaseBID)
	if err != nil {
		return nil, fmt.Errorf("reading database B: %w", err)
	}

	results := make([]TableDrift, 0)
	for _, pair := range pairTables(a.monitored, b.monitored) {
		nameA, nameB := pair[0], pair[1]
		drift := TableDrift{TableName: nameA, Rows: []RowDiff{}}
		switch {
		case nameB == "" && b.has(nameA):
			drift.OnlyMonitoredIn = "A"
		case nameB == "":
			drift.Error = "database B: " + missingTable(nameA).Error()
		case nameA == "" && a.has(nameB):
			drift.TableName, drift.OnlyMonitoredIn = nameB, "B"
		case nameA == "":
			drift.TableName, drift.Error = nameB, "database A: "+missingTable(nameB).Error()
		default:
			if nameA != nameB {
				drift.TableName = nameA + " / " + nameB
			}
			ta, tb := a.monitored[nameA], b.monitored[nameB]
			switch {
			case ta.err != nil:
				drift.Error = "database A: " + ta.err.Error()
			case tb.err != nil:
				drift.Error = "database B: " + tb.err.Error()
			default:
				// A column switched off on either side is left out on both, or it would show as a difference.
				ignored := maps.Clone(ta.ignored)
				maps.Copy(ignored, tb.ignored)
				key := oneKey(ta, tb)
				rowsA, err := ta.snapshotRows(key, ignored)
				if err != nil {
					return nil, err
				}
				rowsB, err := tb.snapshotRows(key, ignored)
				if err != nil {
					return nil, err
				}
				drift.Rows = append(drift.Rows, DiffRows(rowsA, rowsB)...)
			}
		}
		results = append(results, drift)
	}
	return results, nil
}

// oneKey is the key by which the rows of both tables are found. When only one side has a primary
// key, or they have different ones, equal rows would not be recognised: then the key of one side is
// used for both if the other has these columns, and the whole content (nil) if not.
func oneKey(a, b liveTable) []string {
	if slices.Equal(a.key, b.key) {
		return a.key
	}
	missing := func(c string) bool { return !slices.Contains(a.columns, c) || !slices.Contains(b.columns, c) }
	for _, k := range [][]string{a.key, b.key} {
		if len(k) > 0 && !slices.ContainsFunc(k, missing) {
			return k
		}
	}
	return nil
}

func missingTable(name string) error {
	return fmt.Errorf("table %s does not exist or cannot be seen by this login", name)
}

// liveDatabase is what one side of a comparison holds right now.
type liveDatabase struct {
	monitored map[string]liveTable
	all       []string // every table that exists, monitored or not
}

// has reports whether a table exists under this name, or under the same name in another schema.
func (d liveDatabase) has(name string) bool {
	return slices.Contains(d.all, name) || slices.ContainsFunc(d.all, func(t string) bool {
		_, short, dotted := strings.Cut(name, ".")
		return dotted && strings.HasSuffix(t, "."+short)
	})
}

// pairTables matches the tables of two databases, sorted by name; a table without a counterpart is
// paired with "". When each side has just one
// schema the schema's name does not matter: a MySQL table carries its database's name, so
// "staging.rates" is the counterpart of "prod.rates".
func pairTables(a, b map[string]liveTable) [][2]string {
	key := func(name string) string { return name }
	if oneSchema(a) && oneSchema(b) {
		key = func(name string) string { return name[strings.LastIndex(name, ".")+1:] }
	}
	byKey := make(map[string]string, len(b))
	for name := range b {
		byKey[key(name)] = name
	}
	var pairs [][2]string
	for name := range a {
		k := key(name)
		pairs = append(pairs, [2]string{name, byKey[k]})
		delete(byKey, k)
	}
	for _, name := range byKey {
		pairs = append(pairs, [2]string{"", name})
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i][0]+pairs[i][1] < pairs[j][0]+pairs[j][1] })
	return pairs
}

func oneSchema(tables map[string]liveTable) bool {
	schemas := map[string]bool{}
	for name := range tables {
		schema, _, dotted := strings.Cut(name, ".")
		if !dotted {
			return false // SQLite: the whole name is the table
		}
		schemas[schema] = true
	}
	return len(schemas) == 1
}

// loadLiveDatabase connects to a monitored database and fetches current
// rows (not historical snapshots — drift compares live state) for every
// monitored table, keyed by PK where the engine reports one.
func (svc *Service) loadLiveDatabase(ctx context.Context, databaseID string) (liveDatabase, error) {
	var none liveDatabase
	dbCfg, err := svc.store.GetMonitoredDatabase(ctx, databaseID)
	if err != nil {
		return none, err
	}
	if dbCfg == nil {
		return none, fmt.Errorf("monitored database %s not found", databaseID)
	}

	connStr, err := svc.box.DecryptConnection(dbCfg.ConnectionStringEncrypted)
	if err != nil {
		return none, fmt.Errorf("decrypting connection string: %w", err)
	}
	adapter, err := registry.Open(ctx, dbCfg.EngineType, connStr)
	if err != nil {
		return none, err
	}
	defer adapter.Close()

	mappings, err := svc.store.ListMonitoredTableMappings(ctx, databaseID)
	if err != nil {
		return none, err
	}

	metadata, err := adapter.GetMetadata(ctx)
	if err != nil {
		return none, err
	}
	metaByName := adapters.Readable(metadata)

	result := make(map[string]liveTable, len(mappings))
	for _, mapping := range mappings {
		tableMeta, ok := metaByName[mapping.RawTableName]
		if !ok {
			result[mapping.RawTableName] = liveTable{err: missingTable(mapping.RawTableName)}
			continue
		}
		pkColumns := common.PrimaryKeyColumns(tableMeta.Columns)

		rows, err := adapter.FetchTableRows(ctx, mapping.RawTableName)
		if err != nil {
			result[mapping.RawTableName] = liveTable{err: err}
			continue
		}

		ignored, err := svc.ignoredColumns(ctx, mapping.ID, pkColumns)
		if err != nil {
			return none, err
		}
		table := liveTable{rows: rows, key: pkColumns, ignored: ignored}
		for _, c := range tableMeta.Columns {
			table.columns = append(table.columns, c.ColumnName)
		}
		result[mapping.RawTableName] = table
	}
	return liveDatabase{monitored: result, all: slices.Collect(maps.Keys(metaByName))}, nil
}

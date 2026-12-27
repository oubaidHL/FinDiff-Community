// SPDX-License-Identifier: AGPL-3.0-only

package diffengine

import (
	"context"
	"fmt"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/registry"
)

// IntegrityIssue is one broken foreign-key reference found by
// CheckIntegrity: some number of rows in FromTable have a FromColumn value
// that no longer exists in ToTable.ToColumn (the row it used to point to was
// deleted, or never existed).
type IntegrityIssue struct {
	FromTable    string
	FromColumn   string
	ToTable      string
	ToColumn     string
	OrphanedRows int64
}

// CheckIntegrity re-uses the same foreign-key discovery Suggest Groups
// relies on, then runs one read-only orphan-count query per FK — this works
// identically across all 5 engines since CountOrphans is standard SQL, so
// it's the one health check every monitored database gets regardless of
// engine, unlike ListInvalidObjects below.
func (svc *Service) CheckIntegrity(ctx context.Context, databaseID string) ([]IntegrityIssue, error) {
	adapter, _, err := svc.openAdapterFor(ctx, databaseID)
	if err != nil {
		return nil, err
	}
	defer adapter.Close()

	fks, err := adapter.GetForeignKeys(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading foreign keys: %w", err)
	}

	issues := make([]IntegrityIssue, 0)
	for _, fk := range fks {
		count, err := adapter.CountOrphans(ctx, fk.FromTable, fk.FromColumn, fk.ToTable, fk.ToColumn)
		if err != nil {
			// One broken/unreadable FK shouldn't abort the whole check —
			// report what we can and keep going.
			continue
		}
		if count > 0 {
			issues = append(issues, IntegrityIssue{
				FromTable:    fk.FromTable,
				FromColumn:   fk.FromColumn,
				ToTable:      fk.ToTable,
				ToColumn:     fk.ToColumn,
				OrphanedRows: count,
			})
		}
	}
	return issues, nil
}

// InvalidObjectsResult reports whether the engine even has a concept of
// "invalid" compiled objects (only Oracle currently does) so the frontend
// can show an honest "not applicable" instead of an empty list that looks
// like a clean bill of health.
type InvalidObjectsResult struct {
	Supported bool
	Objects   []adapters.InvalidObject
}

func (svc *Service) CheckInvalidObjects(ctx context.Context, databaseID string) (InvalidObjectsResult, error) {
	adapter, _, err := svc.openAdapterFor(ctx, databaseID)
	if err != nil {
		return InvalidObjectsResult{}, err
	}
	defer adapter.Close()

	lister, ok := adapter.(adapters.InvalidObjectsSupport)
	if !ok {
		return InvalidObjectsResult{Supported: false}, nil
	}

	objects, err := lister.ListInvalidObjects(ctx)
	if err != nil {
		return InvalidObjectsResult{}, fmt.Errorf("listing invalid objects: %w", err)
	}
	return InvalidObjectsResult{Supported: true, Objects: objects}, nil
}

// openAdapterFor decrypts the stored connection string and builds the
// matching engine adapter — the same pattern SuggestGroups and
// CompareDatabases already use, pulled out since health.go now needs it too.
func (svc *Service) openAdapterFor(ctx context.Context, databaseID string) (adapters.DBAdapter, *string, error) {
	dbCfg, err := svc.store.GetMonitoredDatabase(ctx, databaseID)
	if err != nil {
		return nil, nil, err
	}
	if dbCfg == nil {
		return nil, nil, fmt.Errorf("monitored database %s not found", databaseID)
	}

	connStr, err := svc.box.DecryptConnection(dbCfg.ConnectionStringEncrypted)
	if err != nil {
		return nil, nil, fmt.Errorf("decrypting connection string: %w", err)
	}
	adapter, err := registry.Open(ctx, dbCfg.EngineType, connStr)
	if err != nil {
		return nil, nil, err
	}
	return adapter, &dbCfg.EngineType, nil
}

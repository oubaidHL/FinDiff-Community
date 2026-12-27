// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters"
)

// tableListAge is how long a scanned table list is reused. Watching a whole schema sends
// one request per table, and each would otherwise read the schema again. A list that is a
// minute old is safe: every scan checks the name against the list of that moment.
const tableListAge = time.Minute

type tableList struct {
	mu         sync.Mutex
	connection string // encrypted; a changed connection starts a new list
	read       time.Time
	tables     map[string]adapters.TableMetadata
}

// checkTable refuses a name that is not in the scanned table list of the database, and
// returns the status to answer with. Every route that takes a table name to read must use it.
func (s *Server) checkTable(ctx context.Context, databaseID, name string) (int, error) {
	dbCfg, err := s.store.GetMonitoredDatabase(ctx, databaseID)
	if err != nil {
		return http.StatusInternalServerError, err
	}
	if dbCfg == nil {
		return http.StatusNotFound, errors.New("database not found")
	}
	v, _ := s.tableLists.LoadOrStore(databaseID, &tableList{})
	l := v.(*tableList)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.connection == dbCfg.ConnectionStringEncrypted && time.Since(l.read) < tableListAge {
		if _, ok := l.tables[name]; ok {
			return 0, nil
		}
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	adapter, _, err := s.openAdapter(ctx, databaseID)
	if err != nil {
		return http.StatusBadGateway, fmt.Errorf("connection failed: %w", err)
	}
	if adapter == nil {
		return http.StatusNotFound, errors.New("database not found")
	}
	defer adapter.Close()
	scanned, err := adapter.GetMetadata(ctx)
	if err != nil {
		return http.StatusBadGateway, fmt.Errorf("reading the table list failed: %w", err)
	}
	l.connection, l.read, l.tables = dbCfg.ConnectionStringEncrypted, time.Now(), adapters.Readable(scanned)
	if _, ok := l.tables[name]; !ok {
		return http.StatusBadRequest, adapters.ErrUnknownTable(name)
	}
	return 0, nil
}

func (s *Server) isMapped(ctx context.Context, databaseID, name string) bool {
	mappings, _ := s.store.ListTableMappings(ctx, databaseID)
	for _, m := range mappings {
		if m.RawTableName == name {
			return true
		}
	}
	return false
}

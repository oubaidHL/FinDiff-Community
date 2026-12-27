// SPDX-License-Identifier: AGPL-3.0-only

// Package registry is the one place that knows about every concrete engine
// package, so it lives above them and imports the shared adapters package
// separately from the engine packages to avoid an import cycle
// (adapters <- engine packages <- registry).
package registry

import (
	"context"
	"fmt"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/mssql"
	"github.com/networkini/findiff/backend/internal/adapters/mysql"
	"github.com/networkini/findiff/backend/internal/adapters/oracle"
	"github.com/networkini/findiff/backend/internal/adapters/postgres"
	"github.com/networkini/findiff/backend/internal/adapters/sqlite"
)

// New builds a DBAdapter for the given engine_type (as stored on
// monitored_databases) and a decrypted connection string.
func New(engineType, connStr string) (adapters.DBAdapter, error) {
	switch engineType {
	case "postgres":
		return postgres.New(connStr)
	case "mysql", "mariadb":
		return mysql.New(connStr)
	case "mssql":
		return mssql.New(connStr)
	case "oracle":
		return oracle.New(connStr)
	case "sqlite":
		return sqlite.New(connStr)
	default:
		return nil, fmt.Errorf("unsupported engine_type: %q", engineType)
	}
}

// abortGrace is how long a driver gets to stop by itself after its context has ended.
const abortGrace = 5 * time.Second

// Open is New for work that ends with ctx: a driver that keeps waiting for the server after that
// has its connections cut.
func Open(ctx context.Context, engineType, connStr string) (adapters.DBAdapter, error) {
	a, err := New(engineType, connStr)
	if err != nil {
		return nil, err
	}
	if ab, ok := a.(adapters.Aborter); ok {
		context.AfterFunc(ctx, func() { time.AfterFunc(abortGrace, ab.Abort) })
	}
	return a, nil
}

// NewWriter builds the write-capable adapter used by dump import. Only engines
// whose write path has been verified against a real server are listed; the
// others deliberately return an error rather than ship untested INSERT logic.
func NewWriter(engineType, connStr string) (adapters.RowWriter, error) {
	switch engineType {
	case "postgres":
		return postgres.NewWriter(connStr)
	case "mysql", "mariadb":
		return mysql.NewWriter(connStr)
	case "sqlite":
		return sqlite.NewWriter(connStr)
	case "mssql":
		return mssql.NewWriter(connStr)
	case "oracle":
		return oracle.NewWriter(connStr)
	default:
		return nil, fmt.Errorf("unsupported engine_type: %q", engineType)
	}
}

// CanImport reports whether NewWriter supports the engine.
func CanImport(engineType string) bool {
	switch engineType {
	case "postgres", "mysql", "mariadb", "sqlite", "mssql", "oracle":
		return true
	}
	return false
}

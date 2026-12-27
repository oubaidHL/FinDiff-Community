// SPDX-License-Identifier: AGPL-3.0-only

package common_test

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/adapters/registry"
)

// A server that accepts the connection and then says nothing must not hold a scan for ever.
func TestASilentServerEndsTheSignIn(t *testing.T) {
	t.Cleanup(common.SetSignInLimit(200 * time.Millisecond))
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			if _, err := l.Accept(); err != nil { // accepted, and never answered
				return
			}
		}
	}()
	at := l.Addr().String()
	for engine, dsn := range map[string]string{
		"mssql":    "sqlserver://u:p@" + at + "?database=x&encrypt=disable",
		"oracle":   "oracle://u:p@" + at + "/x",
		"postgres": "postgres://u:p@" + at + "/x?sslmode=disable",
		"mysql":    "u:p@tcp(" + at + ")/x",
	} {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			a, err := registry.Open(context.Background(), engine, dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			done := make(chan error, 1)
			go func() { _, err := a.GetMetadata(context.Background()); done <- err }()
			select {
			case err := <-done:
				if err == nil || !strings.Contains(err.Error(), "did not finish the sign-in") {
					t.Fatalf("got %v", err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("still waiting for the server")
			}
		})
	}
}

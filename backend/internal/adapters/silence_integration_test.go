// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package adapters_test

import (
	"context"
	"io"
	"net"
	"net/url"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters/registry"
)

// A network that goes silent in the middle of a query (a firewall that drops the connection, a
// server that hangs) must not hold a scan longer than its time limit.
func TestAServerThatGoesSilentDoesNotHoldTheScan(t *testing.T) {
	for engine, env := range map[string]string{"mssql": "FINDIFF_TEST_MSSQL", "oracle": "FINDIFF_TEST_ORACLE", "postgres": "FINDIFF_TEST_POSTGRES"} {
		t.Run(engine, func(t *testing.T) {
			if os.Getenv(env) == "" {
				t.Skip(env + " is not set")
			}
			dsn, err := url.Parse(os.Getenv(env))
			if err != nil {
				t.Fatal(err)
			}
			var silent atomic.Bool
			dsn.Host = silentProxy(t, dsn.Host, &silent)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			a, err := registry.Open(ctx, engine, dsn.String())
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			if _, err := a.GetMetadata(ctx); err != nil {
				t.Fatal(err)
			}
			silent.Store(true)
			time.AfterFunc(time.Second, cancel)
			done := make(chan error, 1)
			go func() { _, err := a.GetMetadata(ctx); done <- err }()
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("a silent server gave an answer")
				}
			case <-time.After(20 * time.Second):
				t.Fatal("still waiting 19 s after the time was over")
			}
		})
	}
}

// silentProxy forwards to target until silent is set; then the connections stay open but nothing
// passes any more.
func silentProxy(t *testing.T, target string, silent *atomic.Bool) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	pass := func(to, from net.Conn) {
		buf := make([]byte, 32<<10)
		for {
			n, err := from.Read(buf)
			if err != nil {
				if err == io.EOF && !silent.Load() {
					to.Close()
				}
				return
			}
			if !silent.Load() {
				to.Write(buf[:n])
			}
		}
	}
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", target)
			if err != nil {
				in.Close()
				continue
			}
			go pass(out, in)
			go pass(in, out)
		}
	}()
	return l.Addr().String()
}

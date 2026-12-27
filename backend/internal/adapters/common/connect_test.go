// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"context"
	"errors"
	"testing"
	"time"

	"net"
)

func TestCutEndsAReadThatWaitsForTheServer(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	var conns Conns
	conn, err := conns.DialContext(context.Background(), "tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(50*time.Millisecond, conns.Cut)
	done := make(chan error, 1)
	go func() { _, err := conn.Read(make([]byte, 1)); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatalf("read ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the read still waits after Cut")
	}
	if _, err := conns.DialContext(context.Background(), "tcp", l.Addr().String()); err == nil {
		t.Fatal("a new connection opened after Cut")
	}
}

// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
)

// signInLimit is how long a server may take to accept a sign-in. One that accepts the connection
// and then says nothing would otherwise hold a scan for its whole time limit.
var signInLimit = 30 * time.Second

var errSignInTooSlow = errors.New("the server accepted the connection but did not finish the sign-in in time")

// Conns opens the network connections of one adapter and remembers them, so that they can be cut.
// The SQL Server and Oracle drivers do not always obey the end of a context while they wait for the
// server; closing the connection under them is the only thing that always wakes them up.
type Conns struct {
	mu   sync.Mutex
	open map[*trackedConn]struct{}
	cut  bool
}

type trackedConn struct {
	net.Conn
	conns *Conns
}

func (c *trackedConn) Close() error {
	c.conns.mu.Lock()
	delete(c.conns.open, c)
	c.conns.mu.Unlock()
	return c.Conn.Close()
}

// signInKey carries the *signInConns of the sign-in a connection is opened for.
type signInKey struct{}

type signInConns struct {
	mu    sync.Mutex
	conns []net.Conn
}

func (c *Conns) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	d := net.Dialer{KeepAlive: 30 * time.Second}
	raw, err := d.DialContext(ctx, network, address)
	if err != nil {
		return nil, err
	}
	conn := &trackedConn{Conn: raw, conns: c}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cut {
		raw.Close()
		return nil, net.ErrClosed
	}
	if c.open == nil {
		c.open = map[*trackedConn]struct{}{}
	}
	c.open[conn] = struct{}{}
	if s, ok := ctx.Value(signInKey{}).(*signInConns); ok {
		s.mu.Lock()
		s.conns = append(s.conns, conn)
		s.mu.Unlock()
	}
	return conn, nil
}

// Cut closes every connection and lets no new one open.
func (c *Conns) Cut() {
	c.mu.Lock()
	c.cut = true
	open := make([]*trackedConn, 0, len(c.open))
	for conn := range c.open {
		open = append(open, conn)
	}
	c.mu.Unlock()
	for _, conn := range open {
		conn.Close()
	}
}

// OpenDB is sql.Open with a limit on the time a sign-in may take.
func OpenDB(driverName, dsn string) (*sql.DB, error) {
	db, err := sql.Open(driverName, dsn)
	if err != nil {
		return nil, err
	}
	d, ok := db.Driver().(driver.DriverContext)
	if !ok {
		return db, nil
	}
	db.Close() // nothing was opened yet
	c, err := d.OpenConnector(dsn)
	if err != nil {
		return nil, err
	}
	return OpenConnector(c), nil
}

// OpenConnector is OpenDB for a driver that was set up by hand.
func OpenConnector(c driver.Connector) *sql.DB { return sql.OpenDB(limitedSignIn{c}) }

type limitedSignIn struct{ driver.Connector }

func (l limitedSignIn) Connect(parent context.Context) (driver.Conn, error) {
	dialed := &signInConns{}
	ctx, cancel := context.WithTimeout(context.WithValue(parent, signInKey{}, dialed), signInLimit)
	defer cancel()
	stop := context.AfterFunc(ctx, func() {
		dialed.mu.Lock()
		defer dialed.mu.Unlock()
		for _, c := range dialed.conns {
			c.Close()
		}
	})
	conn, err := l.Connector.Connect(ctx)
	if !stop() && err == nil { // the limit struck in the last moment: its connection is closed
		conn.Close()
		err = context.Cause(ctx)
	}
	if err != nil && ctx.Err() != nil && parent.Err() == nil {
		return nil, fmt.Errorf("%w (%v): %v", errSignInTooSlow, signInLimit, err)
	}
	return conn, err
}

// SPDX-License-Identifier: AGPL-3.0-only

package registry

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Connection errors are shown to viewers and kept in System Health, so a mistyped
// address must not put the password into them.
func TestMistypedAddressesDoNotShowThePassword(t *testing.T) {
	for _, c := range [][2]string{
		{"mysql", "app:p@SECRET/shop"},
		{"mysql", "app:pass@SECRET(x)/shop"},
		{"mysql", "app:SECRET"},
		{"postgres", "host=127.0.0.1 port=1 user=app pass word = SECRET"},
		{"postgres", "host=127.0.0.1 port=1 user=app password=my SECRET"},
		{"postgres", "host=127.0.0.1 port=1 password:SECRET"},
		{"postgres", "postgres://app:x%SECRET@127.0.0.1:1/shop"},
		{"mssql", "sqlserver://app:x%SECRET@127.0.0.1:1"},
		{"mssql", "server=127.0.0.1;port=1;user id=app;pass word=SECRET"},
		{"oracle", "oracle://app:x%SECRET@127.0.0.1:1/shop"},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		a, err := New(c[0], c[1])
		if err == nil {
			_, err = a.GetMetadata(ctx)
			a.Close()
		}
		cancel()
		if err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s %s: %v", c[0], c[1], err)
		}
	}
}

func TestOrdinaryAddressesAreAccepted(t *testing.T) {
	for _, c := range [][2]string{
		{"mysql", "app:p@ss/w(o)rd@tcp(db.example:3306)/shop?parseTime=true"},
		{"mysql", "app@unix(/run/mysqld/mysqld.sock)/shop"},
		{"mysql", "app:pw@/shop"},
		{"mysql", "app:pw@tcp([::1]:3306)/"},
		{"postgres", "postgres://app:p%40ss@db.example/shop?sslmode=require"},
		{"postgres", "host=db.example user=app password='my secret' dbname=shop"},
		{"postgres", ""},
	} {
		a, err := New(c[0], c[1])
		if err != nil {
			t.Errorf("%s %s: %v", c[0], c[1], err)
			continue
		}
		a.Close()
	}
}

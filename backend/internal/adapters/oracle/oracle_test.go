// SPDX-License-Identifier: AGPL-3.0-only

package oracle

import (
	"strings"
	"testing"
)

func TestInvalidAddressErrorHidesThePassword(t *testing.T) {
	_, err := New("oracle://app:s3cr%etPW@127.0.0.1:1521/x")
	if err == nil || strings.Contains(err.Error(), "s3cr") {
		t.Fatalf("got %v", err)
	}
}

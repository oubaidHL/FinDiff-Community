// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"fmt"
	"slices"
	"testing"
)

func TestListedKeepsTheNamedTables(t *testing.T) {
	type row = map[string]interface{}
	key := func(r row) string { return Text(r["t"]) }
	read := func(names []string) ([]row, error) {
		if len(names) > namesAtOnce {
			t.Fatalf("%d names at once", len(names))
		}
		var out []row
		for _, n := range []string{"a", "b", "c", "d"} { // d stands last
			if names == nil || slices.Contains(names, n) {
				out = append(out, row{"t": n})
			}
		}
		return out, nil
	}
	many := []string{"d", "b"}
	for i := range 2 * namesAtOnce {
		many = append(many, fmt.Sprint("other", i))
	}
	for _, c := range []struct {
		limit int
		names []string
		want  string
		cut   bool
	}{{4, many, "[a b c d]", false}, {2, nil, "[a b]", true}, {2, many, "[b d a]", true}} {
		rows, cut, err := Listed(c.limit, c.names, read, key)
		got := []string{}
		for _, r := range rows {
			got = append(got, key(r))
		}
		if fmt.Sprint(got) != c.want || cut != c.cut || err != nil {
			t.Errorf("limit %d: %v %v %v", c.limit, got, cut, err)
		}
	}
}

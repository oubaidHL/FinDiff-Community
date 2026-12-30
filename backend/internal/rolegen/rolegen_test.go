// SPDX-License-Identifier: AGPL-3.0-only

package rolegen

import (
	"strings"
	"testing"

	"github.com/networkini/findiff/backend/internal/adapters/oracle"
)

func TestStatisticsGrants(t *testing.T) {
	for engine, want := range map[string][]string{
		"oracle":   {"GRANT SELECT ON \"A\".\"T\" TO r;", "-- GRANT SELECT_CATALOG_ROLE TO r;", "show the code of all jobs"},
		"mysql":    {"GRANT SELECT ON mysql.innodb_table_stats TO 'r'@'%';"},
		"postgres": {"needs no other right"},
		"mssql":    {"needs no other right"},
	} {
		res, err := Generate(engine, "r", []string{"A.T"})
		if err != nil {
			t.Fatal(err)
		}
		if engine == "oracle" {
			for _, v := range oracle.StatisticsViews {
				want = append(want, "GRANT SELECT ON SYS."+v+" TO r;")
			}
		}
		for _, w := range want {
			if !strings.Contains(res.SQL, w) {
				t.Errorf("%s: no %q in\n%s", engine, w, res.SQL)
			}
		}
		for _, line := range strings.Split(res.SQL, "\n") {
			upper := strings.ToUpper(line)
			if strings.HasPrefix(upper, "GRANT") && !strings.HasPrefix(upper, "GRANT SELECT ON ") && !strings.HasPrefix(upper, "GRANT USAGE ") && !strings.HasPrefix(upper, "GRANT CREATE SESSION ") {
				t.Errorf("%s grants more than reading: %s", engine, line)
			}
		}
	}
}

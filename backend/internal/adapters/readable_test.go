// SPDX-License-Identifier: AGPL-3.0-only

package adapters

import "testing"

func TestReadableLeavesOutNamesThatCouldMeanAnotherTable(t *testing.T) {
	m := Readable([]TableMetadata{{TableName: "loans"}, {SchemaName: "dbo", TableName: "loans"}, {TableName: "mysql.user"}, {SchemaName: "hr", TableName: "dbo.salaries"}, {SchemaName: "hr.dbo", TableName: "salaries"}})
	if len(m) != 2 || m["loans"].TableName != "loans" || m["dbo.loans"].SchemaName != "dbo" {
		t.Errorf("got %v", m)
	}
}

// SPDX-License-Identifier: AGPL-3.0-only

package common

import "strings"

// QuoteDotted quotes each dot-separated segment of an identifier (e.g.
// "public.accounts" -> `"public"."accounts"`) using the given open/close
// quote characters, so each engine's adapter can supply its own dialect
// (double quotes for Postgres/Oracle, backticks for MySQL/MariaDB, brackets
// for MSSQL) without duplicating the splitting logic.
//
// A closing quote inside a name is doubled, which is how all five engines
// escape it. Table and column names can come from a request or an uploaded
// dump, so without this a crafted name could end the quoting and add its own SQL.
func QuoteDotted(name string, open, close byte) string {
	parts := strings.Split(name, ".")
	for i, p := range parts {
		parts[i] = string(open) + strings.ReplaceAll(p, string(close), string(close)+string(close)) + string(close)
	}
	return strings.Join(parts, ".")
}

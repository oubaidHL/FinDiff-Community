// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"regexp"
	"strings"
)

const quotedOrBare = "(\"(?:[^\"]|\"\")+\"|`[^`]+`|\\[[^\\]]+\\]|[^\\s(]+)"

var (
	createTableName = regexp.MustCompile(`(?is)^(\s*CREATE\s+(?:TEMP(?:ORARY)?\s+)?TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?)` + quotedOrBare)
	indexOnTable    = regexp.MustCompile(`(?is)(\sON\s+(?:ONLY\s+)?)` + quotedOrBare)
)

// TokenizeCreateTable replaces the table name that follows CREATE TABLE with
// the {{self}} token. ok is false when the statement does not look like one.
func TokenizeCreateTable(stmt string) (string, bool) {
	if !createTableName.MatchString(stmt) {
		return stmt, false
	}
	return createTableName.ReplaceAllString(stmt, "${1}{{self}}"), true
}

// TokenizeIndexTable replaces the table name that follows the first ON in a
// CREATE INDEX statement with {{self}}.
func TokenizeIndexTable(stmt string) (string, bool) {
	loc := indexOnTable.FindStringSubmatchIndex(stmt)
	if loc == nil {
		return stmt, false
	}
	return stmt[:loc[3]] + "{{self}}" + stmt[loc[1]:], true
}

// TableToken is the token for another table of the same dump.
func TableToken(qualifiedName string) string { return "{{t:" + qualifiedName + "}}" }

// JoinQuoted renders a comma-separated list of quoted identifiers.
func JoinQuoted(names []string, quote func(string) string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = quote(n)
	}
	return strings.Join(q, ", ")
}

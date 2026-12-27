// SPDX-License-Identifier: AGPL-3.0-only

// Package readonly is a defense-in-depth guard: every adapter routes its
// queries through Check before executing against a monitored database, so a
// bug or injection in query-building code cannot turn into a write. This is
// not a substitute for connecting with a SELECT-only database role — see
// docs/READONLY.md — it's a second, independent layer.
package readonly

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	blockLineComment  = regexp.MustCompile(`--[^\n]*`)
	blockBlockComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	leadingSelect     = regexp.MustCompile(`(?is)^\s*(SELECT|WITH)\b`)
	forbiddenKeyword  = regexp.MustCompile(`(?is)\b(INSERT|UPDATE|DELETE|DROP|ALTER|TRUNCATE|CREATE|GRANT|REVOKE|EXEC|EXECUTE|MERGE|CALL|REPLACE|INTO|SHUTDOWN|KILL|BACKUP|RESTORE|DBCC|RECONFIGURE|DENY|WRITETEXT|UPDATETEXT|BULK|WAITFOR)\b`)
	// quotedName is a quoted table or column name made of harmless characters only. A name with a
	// quote, a bracket, a semicolon, a $ or a comment sign in it is left for the other checks to
	// judge, so text that merely looks quoted in one dialect can never hide a statement.
	quotedName         = regexp.MustCompile("(?:\"[\\p{L}\\p{N}_ .:#@&%+-]+\"|`[\\p{L}\\p{N}_ .:#@&%+-]+`|\\[[\\p{L}\\p{N}_ .:#@&%+-]+\\])")
	statementSeparator = regexp.MustCompile(`;\s*\S`)
)

// Check returns an error if stmt is anything other than a single read-only
// SELECT/WITH statement. It looks at the text without its comments, so "-- ; DROP TABLE" style
// tricks can't hide a second statement from the separator check, and with them: what looks like a
// comment can be part of a text ('--'), and MySQL runs what is in /*! */. Quoted names
// do not count: a table called "update" can be read like any other.
func Check(stmt string) error {
	whole := quotedName.ReplaceAllString(stmt, " quoted_name ")
	stripped := blockBlockComment.ReplaceAllString(whole, " ")
	stripped = blockLineComment.ReplaceAllString(stripped, " ")
	trimmed := strings.TrimSpace(stripped)

	if trimmed == "" {
		return fmt.Errorf("readonly guard: empty statement")
	}

	if !leadingSelect.MatchString(trimmed) {
		return fmt.Errorf("readonly guard: statement must start with SELECT or WITH")
	}

	for _, text := range []string{trimmed, whole} {
		if forbiddenKeyword.MatchString(text) {
			return fmt.Errorf("readonly guard: statement contains a forbidden write/DDL keyword")
		}
		if statementSeparator.MatchString(strings.TrimRight(strings.TrimSpace(text), ";")) {
			return fmt.Errorf("readonly guard: multiple statements are not allowed")
		}
	}
	return nil
}

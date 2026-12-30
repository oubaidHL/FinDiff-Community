// SPDX-License-Identifier: AGPL-3.0-only

// Package rolegen generates the exact GRANT SQL for a dedicated, read-only
// database role scoped to the tables FinDiff is registered to monitor — so a
// DBA doesn't have to hand-derive it themselves, per engine, as a
// precondition for trusting FinDiff with credentials.
package rolegen

import (
	"fmt"
	"strings"

	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/adapters/oracle"
)

// Result is what a caller renders: either SQL to run, or (for an engine with
// no role/grant concept, i.e. SQLite) an explanatory note instead.
type Result struct {
	Engine string `json:"engine"`
	SQL    string `json:"sql,omitempty"`
	Note   string `json:"note,omitempty"`
}

// PlaceholderPassword is emitted in every generated CREATE ROLE/USER/LOGIN
// statement instead of a real secret — FinDiff never invents or displays a
// credential it wasn't given, so the DBA fills this in themselves before
// running the statement.
const PlaceholderPassword = "CHANGE_ME"

// DefaultRoleName is used when the caller doesn't ask for a specific name.
const DefaultRoleName = "findiff_reader"

// Generate builds the read-only role SQL for engineType, scoped to the given
// qualified table names — table_mappings.raw_table_name values, already
// "schema.table" or bare "table" per adapters.TableMetadata.QualifiedName,
// so no further schema/database resolution is needed here.
func Generate(engineType, roleName string, tables []string) (Result, error) {
	if roleName == "" {
		roleName = DefaultRoleName
	}

	switch engineType {
	case "postgres":
		return generatePostgres(roleName, tables), nil
	case "mysql", "mariadb":
		return generateMySQL(roleName, tables), nil
	case "mssql":
		return generateMSSQL(roleName, tables), nil
	case "oracle":
		return generateOracle(roleName, tables), nil
	case "sqlite":
		return Result{
			Engine: engineType,
			Note: "SQLite has no user/role system, so there is no GRANT SQL to generate. " +
				"Restrict access at the OS file-permission level instead — e.g. `chmod 440` the " +
				"database file and run FinDiff as a user in the same group, with no write " +
				"permission on the file or its containing directory.",
		}, nil
	default:
		return Result{}, fmt.Errorf("unknown engine type %q", engineType)
	}
}

func generatePostgres(role string, tables []string) Result {
	var b strings.Builder
	fmt.Fprintf(&b, "CREATE ROLE %s WITH LOGIN PASSWORD '%s';\n", role, PlaceholderPassword)
	for _, schema := range uniqueSchemas(tables) {
		fmt.Fprintf(&b, "GRANT USAGE ON SCHEMA %s TO %s;\n", common.QuoteDotted(schema, '"', '"'), role)
	}
	for _, t := range tables {
		fmt.Fprintf(&b, "GRANT SELECT ON %s TO %s;\n", common.QuoteDotted(t, '"', '"'), role)
	}
	b.WriteString("-- The Statistics page needs no other right.\n")
	return Result{Engine: "postgres", SQL: b.String()}
}

func generateMySQL(role string, tables []string) Result {
	var b strings.Builder
	fmt.Fprintf(&b, "CREATE USER '%s'@'%%' IDENTIFIED BY '%s';\n", role, PlaceholderPassword)
	for _, t := range tables {
		fmt.Fprintf(&b, "GRANT SELECT ON %s TO '%s'@'%%';\n", common.QuoteDotted(t, '`', '`'), role)
	}
	b.WriteString("\n-- For the Statistics page: when the statistics of each table were gathered.\n")
	fmt.Fprintf(&b, "GRANT SELECT ON mysql.innodb_table_stats TO '%s'@'%%';\n", role)
	b.WriteString("FLUSH PRIVILEGES;\n")
	return Result{Engine: "mysql", SQL: b.String()}
}

func generateMSSQL(role string, tables []string) Result {
	var b strings.Builder
	fmt.Fprintf(&b, "CREATE LOGIN %s WITH PASSWORD = '%s';\n", role, PlaceholderPassword)
	fmt.Fprintf(&b, "CREATE USER %s FOR LOGIN %s;\n", role, role)
	for _, t := range tables {
		fmt.Fprintf(&b, "GRANT SELECT ON %s TO %s;\n", common.QuoteDotted(t, '[', ']'), role)
	}
	b.WriteString("-- The Statistics page needs no other right.\n")
	return Result{Engine: "mssql", SQL: b.String()}
}

func generateOracle(role string, tables []string) Result {
	var b strings.Builder
	fmt.Fprintf(&b, "CREATE USER %s IDENTIFIED BY \"%s\";\n", role, PlaceholderPassword)
	fmt.Fprintf(&b, "GRANT CREATE SESSION TO %s;\n", role)
	for _, t := range tables {
		fmt.Fprintf(&b, "GRANT SELECT ON %s TO %s;\n", common.QuoteDotted(t, '"', '"'), role)
	}
	b.WriteString("\n-- For the Statistics page: the state of the optimizer statistics and the runs that gather them.\n" +
		"-- Run this part as SYS (SYSDBA). These views hold no table data. Leave out what you do not want to give:\n" +
		"-- the page says what is missing.\n" +
		"-- DBA_SCHEDULER_JOBS and DBA_SCHEDULER_PROGRAMS show the code of all jobs. Leave them out when somebody\n" +
		"-- wrote a password in one: FinDiff then only knows the jobs that you name in its settings.\n")
	for _, v := range oracle.StatisticsViews {
		fmt.Fprintf(&b, "GRANT SELECT ON SYS.%s TO %s;\n", v, role)
	}
	fmt.Fprintf(&b, "-- Or one wider grant instead of the lines above, which opens the whole data dictionary:\n-- GRANT SELECT_CATALOG_ROLE TO %s;\n", role)
	return Result{Engine: "oracle", SQL: b.String()}
}

// uniqueSchemas extracts the distinct schema portion of each "schema.table"
// name (bare table names with no schema are skipped), preserving first-seen
// order so the generated SQL's schema GRANTs come out in a stable sequence.
func uniqueSchemas(tables []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range tables {
		idx := strings.LastIndex(t, ".")
		if idx < 0 {
			continue
		}
		schema := t[:idx]
		if !seen[schema] {
			seen[schema] = true
			out = append(out, schema)
		}
	}
	return out
}

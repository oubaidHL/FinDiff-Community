// SPDX-License-Identifier: AGPL-3.0-only

package mysql

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
)

var onUpdate = regexp.MustCompile(`(?i)on update (\S+(?:\(\d*\))?)`)

// TableDefinition rebuilds a table from information_schema (the read-only guard
// forbids SHOW CREATE TABLE): exact column types, character set and collation,
// NOT NULL, defaults, AUTO_INCREMENT, primary key, unique keys, then indexes and
// foreign keys for after the load.
//
// Not carried over: check constraints, functional indexes, partitioning,
// generated-column expressions (such columns become plain columns because their
// values are written from the dump) and triggers.
func (a *Adapter) TableDefinition(ctx context.Context, name string) (*adapters.TableDef, error) {
	schema, table := "", name
	if i := strings.Index(name, "."); i >= 0 {
		schema, table = name[:i], name[i+1:]
	}
	if schema == "" {
		if err := a.db.QueryRowContext(ctx, `SELECT DATABASE()`).Scan(&schema); err != nil {
			return nil, err
		}
	}
	var version string
	_ = a.db.QueryRowContext(ctx, `SELECT VERSION()`).Scan(&version)
	maria := strings.Contains(strings.ToLower(version), "mariadb")

	rows, err := a.db.QueryContext(ctx, `
		SELECT column_name, column_type, is_nullable, column_default, extra, character_set_name, collation_name
		FROM information_schema.columns WHERE table_schema = ? AND table_name = ? ORDER BY ordinal_position`, schema, table)
	if err != nil {
		return nil, fmt.Errorf("reading the columns of %s: %w", name, err)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var col, typ, nullable, extra string
		var def, charset, collation sql.NullString
		if err := rows.Scan(&col, &typ, &nullable, &def, &extra, &charset, &collation); err != nil {
			return nil, err
		}
		line := quoteIdent(col) + " " + typ
		if charset.Valid && collation.Valid {
			line += " CHARACTER SET " + charset.String + " COLLATE " + collation.String
		}
		generated := strings.Contains(strings.ToLower(extra), "generated") && !strings.Contains(strings.ToLower(extra), "default_generated")
		if nullable == "NO" {
			line += " NOT NULL"
		} else if def.Valid && !generated && strings.ToUpper(def.String) != "NULL" {
			line += " NULL" // explicit, so a TIMESTAMP column does not turn NOT NULL
		}
		if !generated && def.Valid && !(maria && strings.ToUpper(def.String) == "NULL") {
			line += " DEFAULT " + renderDefault(def.String, extra, maria)
		}
		if m := onUpdate.FindStringSubmatch(extra); m != nil && !generated {
			line += " ON UPDATE " + m[1]
		}
		if strings.Contains(strings.ToLower(extra), "auto_increment") {
			line += " AUTO_INCREMENT"
		}
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(lines) == 0 {
		return nil, fmt.Errorf("%s has no columns", name)
	}

	type idx struct {
		unique, fulltext bool
		cols             []string
		bad              bool
	}
	order := []string{}
	indexes := map[string]*idx{}
	srows, err := a.db.QueryContext(ctx, `
		SELECT index_name, non_unique, column_name, sub_part, index_type
		FROM information_schema.statistics WHERE table_schema = ? AND table_name = ?
		ORDER BY index_name, seq_in_index`, schema, table)
	if err != nil {
		return nil, fmt.Errorf("reading the indexes of %s: %w", name, err)
	}
	defer srows.Close()
	for srows.Next() {
		var iname, itype string
		var nonUnique int
		var col sql.NullString
		var sub sql.NullInt64
		if err := srows.Scan(&iname, &nonUnique, &col, &sub, &itype); err != nil {
			return nil, err
		}
		ix := indexes[iname]
		if ix == nil {
			ix = &idx{unique: nonUnique == 0, fulltext: strings.EqualFold(itype, "FULLTEXT")}
			indexes[iname] = ix
			order = append(order, iname)
		}
		if !col.Valid { // a functional index: not carried over
			ix.bad = true
			continue
		}
		c := quoteIdent(col.String)
		if sub.Valid {
			c += fmt.Sprintf("(%d)", sub.Int64)
		}
		ix.cols = append(ix.cols, c)
	}
	if err := srows.Err(); err != nil {
		return nil, err
	}
	var after []string
	for _, n := range order {
		ix := indexes[n]
		if ix.bad || len(ix.cols) == 0 {
			continue
		}
		list := strings.Join(ix.cols, ", ")
		switch {
		case n == "PRIMARY":
			lines = append(lines, "PRIMARY KEY ("+list+")")
		case ix.unique:
			lines = append(lines, "UNIQUE KEY "+quoteIdent(n)+" ("+list+")")
		case ix.fulltext:
			after = append(after, "CREATE FULLTEXT INDEX "+quoteIdent(n)+" ON {{self}} ("+list+")")
		default:
			after = append(after, "CREATE INDEX "+quoteIdent(n)+" ON {{self}} ("+list+")")
		}
	}

	frows, err := a.db.QueryContext(ctx, `
		SELECT k.constraint_name, k.column_name, k.referenced_table_schema, k.referenced_table_name, k.referenced_column_name,
		       r.update_rule, r.delete_rule
		FROM information_schema.key_column_usage k
		JOIN information_schema.referential_constraints r
		  ON r.constraint_schema = k.constraint_schema AND r.constraint_name = k.constraint_name AND r.table_name = k.table_name
		WHERE k.table_schema = ? AND k.table_name = ? AND k.referenced_table_name IS NOT NULL
		ORDER BY k.constraint_name, k.ordinal_position`, schema, table)
	if err != nil {
		return nil, fmt.Errorf("reading the foreign keys of %s: %w", name, err)
	}
	defer frows.Close()
	type fk struct {
		cols, refCols    []string
		refSchema, table string
		upd, del         string
	}
	var forder []string
	fks := map[string]*fk{}
	for frows.Next() {
		var cn, col, rs, rt, rc, upd, del string
		if err := frows.Scan(&cn, &col, &rs, &rt, &rc, &upd, &del); err != nil {
			return nil, err
		}
		f := fks[cn]
		if f == nil {
			f = &fk{refSchema: rs, table: rt, upd: upd, del: del}
			fks[cn] = f
			forder = append(forder, cn)
		}
		f.cols = append(f.cols, quoteIdent(col))
		f.refCols = append(f.refCols, quoteIdent(rc))
	}
	if err := frows.Err(); err != nil {
		return nil, err
	}
	for _, cn := range forder {
		f := fks[cn]
		after = append(after, fmt.Sprintf("ALTER TABLE {{self}} ADD CONSTRAINT %s FOREIGN KEY (%s) REFERENCES %s (%s) ON UPDATE %s ON DELETE %s",
			quoteIdent(cn), strings.Join(f.cols, ", "), common.TableToken(f.refSchema+"."+f.table), strings.Join(f.refCols, ", "), f.upd, f.del))
	}

	return &adapters.TableDef{
		Create: "CREATE TABLE {{self}} (\n  " + strings.Join(lines, ",\n  ") + "\n) ENGINE=InnoDB",
		After:  after,
	}, nil
}

// renderDefault writes a column default the way the two servers want it back.
// MySQL reports literals bare and expressions flagged DEFAULT_GENERATED; MariaDB
// reports literals already quoted.
func renderDefault(def, extra string, maria bool) string {
	if maria {
		return def
	}
	if strings.Contains(strings.ToLower(extra), "default_generated") {
		if strings.HasPrefix(strings.ToUpper(def), "CURRENT_TIMESTAMP") {
			return def
		}
		return "(" + def + ")"
	}
	return "'" + strings.ReplaceAll(strings.ReplaceAll(def, `\`, `\\`), "'", "''") + "'"
}

func (w *Writer) TransactionalDDL() bool { return false } // MySQL and MariaDB commit DDL implicitly

func (w *Writer) NewTableName(_ context.Context, dumpName string) (string, error) {
	if i := strings.LastIndex(dumpName, "."); i >= 0 {
		return dumpName[i+1:], nil // created in the connected database
	}
	return dumpName, nil
}

func (w *Writer) QuoteTable(name string) string { return quoteIdent(name) }

func (w *Writer) ExecDDL(ctx context.Context, stmt string) error {
	if _, err := w.db.ExecContext(ctx, stmt); err != nil {
		return fmt.Errorf("running definition: %w", err)
	}
	return nil
}

var (
	_ adapters.TableDefiner = (*Adapter)(nil)
	_ adapters.DDLWriter    = (*Writer)(nil)
)

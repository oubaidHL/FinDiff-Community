// SPDX-License-Identifier: AGPL-3.0-only

package mssql

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/common"
)

func bq(name string) string { return "[" + strings.ReplaceAll(name, "]", "]]") + "]" }

// TableDefinition describes a table from the sys catalog: exact column types,
// identity, defaults, NOT NULL, primary key, unique and check constraints, then
// secondary indexes and foreign keys for after the load.
//
// Computed columns become plain columns of their result type (their values are
// written from the dump). Columnstore, XML and spatial indexes, partitioning,
// user-defined alias types and triggers are not carried over.
func (a *Adapter) TableDefinition(ctx context.Context, name string) (*adapters.TableDef, error) {
	schema, table := "dbo", name
	if i := strings.Index(name, "."); i >= 0 {
		schema, table = name[:i], name[i+1:]
	}
	var oid int64
	if err := a.db.QueryRowContext(ctx, `
		SELECT t.object_id FROM sys.tables t JOIN sys.schemas s ON s.schema_id = t.schema_id
		WHERE s.name = @p1 AND t.name = @p2`, schema, table).Scan(&oid); err != nil {
		return nil, fmt.Errorf("finding %s: %w", name, err)
	}

	crows, err := a.db.QueryContext(ctx, `
		SELECT c.name, t.name, c.max_length, c.precision, c.scale, c.is_nullable, c.is_identity, c.is_computed,
		       CONVERT(bigint, ic.seed_value), CONVERT(bigint, ic.increment_value), dc.definition, c.collation_name
		FROM sys.columns c
		JOIN sys.types t ON t.user_type_id = c.user_type_id
		LEFT JOIN sys.identity_columns ic ON ic.object_id = c.object_id AND ic.column_id = c.column_id
		LEFT JOIN sys.default_constraints dc ON dc.parent_object_id = c.object_id AND dc.parent_column_id = c.column_id
		WHERE c.object_id = @p1 ORDER BY c.column_id`, oid)
	if err != nil {
		return nil, fmt.Errorf("reading the columns of %s: %w", name, err)
	}
	defer crows.Close()
	var lines []string
	for crows.Next() {
		var col, typ string
		var maxLen, prec, scale int
		var nullable, identity, computed bool
		var seed, inc sql.NullInt64
		var def, collation sql.NullString
		if err := crows.Scan(&col, &typ, &maxLen, &prec, &scale, &nullable, &identity, &computed, &seed, &inc, &def, &collation); err != nil {
			return nil, err
		}
		line := bq(col) + " " + columnType(typ, maxLen, prec, scale)
		if collation.Valid && isCharType(typ) {
			line += " COLLATE " + collation.String
		}
		if identity {
			line += fmt.Sprintf(" IDENTITY(%d,%d)", seed.Int64, inc.Int64)
		} else if def.Valid && !computed {
			line += " DEFAULT " + def.String
		}
		if nullable {
			line += " NULL"
		} else {
			line += " NOT NULL"
		}
		lines = append(lines, line)
	}
	if err := crows.Err(); err != nil {
		return nil, err
	}
	if len(lines) == 0 {
		return nil, fmt.Errorf("%s has no columns", name)
	}

	type index struct {
		name, kind        string // kind: PK, UQ, IX
		unique, clustered bool
		keys, included    []string
		filter            string
	}
	var order []string
	idx := map[string]*index{}
	irows, err := a.db.QueryContext(ctx, `
		SELECT i.name, i.is_primary_key, i.is_unique_constraint, i.is_unique, i.type, i.filter_definition,
		       c.name, ic.is_descending_key, ic.is_included_column
		FROM sys.indexes i
		JOIN sys.index_columns ic ON ic.object_id = i.object_id AND ic.index_id = i.index_id
		JOIN sys.columns c ON c.object_id = ic.object_id AND c.column_id = ic.column_id
		WHERE i.object_id = @p1 AND i.type IN (1, 2) AND i.is_hypothetical = 0
		ORDER BY i.index_id, ic.is_included_column, ic.key_ordinal, ic.index_column_id`, oid)
	if err != nil {
		return nil, fmt.Errorf("reading the indexes of %s: %w", name, err)
	}
	defer irows.Close()
	for irows.Next() {
		var iname, col string
		var pk, uc, unique, desc, included bool
		var itype int
		var filter sql.NullString
		if err := irows.Scan(&iname, &pk, &uc, &unique, &itype, &filter, &col, &desc, &included); err != nil {
			return nil, err
		}
		ix := idx[iname]
		if ix == nil {
			ix = &index{name: iname, unique: unique, clustered: itype == 1, filter: filter.String, kind: "IX"}
			if pk {
				ix.kind = "PK"
			} else if uc {
				ix.kind = "UQ"
			}
			idx[iname] = ix
			order = append(order, iname)
		}
		if included {
			ix.included = append(ix.included, bq(col))
		} else {
			c := bq(col)
			if desc {
				c += " DESC"
			}
			ix.keys = append(ix.keys, c)
		}
	}
	if err := irows.Err(); err != nil {
		return nil, err
	}
	var after []string
	for _, n := range order {
		ix := idx[n]
		cl := "NONCLUSTERED"
		if ix.clustered {
			cl = "CLUSTERED"
		}
		switch ix.kind {
		case "PK":
			lines = append(lines, fmt.Sprintf("CONSTRAINT %s PRIMARY KEY %s (%s)", bq(n), cl, strings.Join(ix.keys, ", ")))
		case "UQ":
			lines = append(lines, fmt.Sprintf("CONSTRAINT %s UNIQUE %s (%s)", bq(n), cl, strings.Join(ix.keys, ", ")))
		default:
			stmt := "CREATE "
			if ix.unique {
				stmt += "UNIQUE "
			}
			stmt += cl + " INDEX " + bq(n) + " ON {{self}} (" + strings.Join(ix.keys, ", ") + ")"
			if len(ix.included) > 0 {
				stmt += " INCLUDE (" + strings.Join(ix.included, ", ") + ")"
			}
			if ix.filter != "" {
				stmt += " WHERE " + ix.filter
			}
			after = append(after, stmt)
		}
	}

	krows, err := a.db.QueryContext(ctx, `SELECT name, definition FROM sys.check_constraints WHERE parent_object_id = @p1 AND is_disabled = 0 ORDER BY name`, oid)
	if err != nil {
		return nil, fmt.Errorf("reading the check constraints of %s: %w", name, err)
	}
	defer krows.Close()
	for krows.Next() {
		var cn, cdef string
		if err := krows.Scan(&cn, &cdef); err != nil {
			return nil, err
		}
		lines = append(lines, "CONSTRAINT "+bq(cn)+" CHECK "+cdef)
	}
	if err := krows.Err(); err != nil {
		return nil, err
	}

	frows, err := a.db.QueryContext(ctx, `
		SELECT fk.name, rs.name, rt.name, pc.name, rc.name, fk.delete_referential_action_desc, fk.update_referential_action_desc
		FROM sys.foreign_keys fk
		JOIN sys.foreign_key_columns fkc ON fkc.constraint_object_id = fk.object_id
		JOIN sys.columns pc ON pc.object_id = fkc.parent_object_id AND pc.column_id = fkc.parent_column_id
		JOIN sys.columns rc ON rc.object_id = fkc.referenced_object_id AND rc.column_id = fkc.referenced_column_id
		JOIN sys.tables rt ON rt.object_id = fk.referenced_object_id
		JOIN sys.schemas rs ON rs.schema_id = rt.schema_id
		WHERE fk.parent_object_id = @p1 ORDER BY fk.name, fkc.constraint_column_id`, oid)
	if err != nil {
		return nil, fmt.Errorf("reading the foreign keys of %s: %w", name, err)
	}
	defer frows.Close()
	type fk struct {
		cols, refCols []string
		rs, rt        string
		del, upd      string
	}
	var forder []string
	fks := map[string]*fk{}
	for frows.Next() {
		var fname, rs, rt, pc, rc, del, upd string
		if err := frows.Scan(&fname, &rs, &rt, &pc, &rc, &del, &upd); err != nil {
			return nil, err
		}
		f := fks[fname]
		if f == nil {
			f = &fk{rs: rs, rt: rt, del: strings.ReplaceAll(del, "_", " "), upd: strings.ReplaceAll(upd, "_", " ")}
			fks[fname] = f
			forder = append(forder, fname)
		}
		f.cols = append(f.cols, bq(pc))
		f.refCols = append(f.refCols, bq(rc))
	}
	if err := frows.Err(); err != nil {
		return nil, err
	}
	for _, n := range forder {
		f := fks[n]
		after = append(after, fmt.Sprintf("ALTER TABLE {{self}} ADD CONSTRAINT %s FOREIGN KEY (%s) REFERENCES %s (%s) ON DELETE %s ON UPDATE %s",
			bq(n), strings.Join(f.cols, ", "), common.TableToken(f.rs+"."+f.rt), strings.Join(f.refCols, ", "), f.del, f.upd))
	}

	return &adapters.TableDef{Create: "CREATE TABLE {{self}} (\n  " + strings.Join(lines, ",\n  ") + "\n)", After: after}, nil
}

func isCharType(t string) bool {
	switch t {
	case "char", "varchar", "nchar", "nvarchar", "text", "ntext":
		return true
	}
	return false
}

// columnType writes a sys.types name with its length, precision or scale.
func columnType(t string, maxLen, prec, scale int) string {
	switch t {
	case "char", "varchar", "binary", "varbinary":
		if maxLen == -1 {
			return t + "(MAX)"
		}
		return fmt.Sprintf("%s(%d)", t, maxLen)
	case "nchar", "nvarchar":
		if maxLen == -1 {
			return t + "(MAX)"
		}
		return fmt.Sprintf("%s(%d)", t, maxLen/2) // max_length is in bytes
	case "decimal", "numeric":
		return fmt.Sprintf("%s(%d,%d)", t, prec, scale)
	case "datetime2", "time", "datetimeoffset":
		return fmt.Sprintf("%s(%d)", t, scale)
	case "float":
		if prec == 53 {
			return "float"
		}
		return fmt.Sprintf("float(%d)", prec)
	}
	return t
}

func (w *Writer) TransactionalDDL() bool { return true }

func (w *Writer) NewTableName(_ context.Context, dumpName string) (string, error) {
	if !strings.Contains(dumpName, ".") {
		return "dbo." + dumpName, nil
	}
	if strings.Count(dumpName, ".") > 1 { // a third part would name another database
		return "", fmt.Errorf("the name has more than a schema and a table in it")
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

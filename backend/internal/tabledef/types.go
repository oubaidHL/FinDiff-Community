// SPDX-License-Identifier: AGPL-3.0-only

package tabledef

import (
	"fmt"
	"strings"
)

var mysqlTypes = set(`tinyint smallint mediumint int integer bigint decimal numeric float double real bit boolean bool serial
	char varchar tinytext text mediumtext longtext binary varbinary tinyblob blob mediumblob longblob enum set json
	date datetime timestamp time year geometry point linestring polygon multipoint multilinestring multipolygon geometrycollection geomcollection vector
	uuid inet4 inet6 xmltype`)

var oracleTypes = set(`VARCHAR2 NVARCHAR2 CHAR NCHAR NUMBER FLOAT BINARY_FLOAT BINARY_DOUBLE DATE CLOB NCLOB BLOB BFILE RAW LONG ROWID UROWID JSON BOOLEAN`)

// pgKeywordTypes are the names the PostgreSQL grammar treats specially; every other
// type name can be quoted like any name.
var pgKeywordTypes = set(`smallint int integer bigint float real numeric decimal boolean bit character`)

// typeName reads a column type and writes it again. Numbers are the only free part
// of a known type; the name of a type FinDiff does not know is quoted, so it is only
// ever a name.
func (p *parser) typeName(ts *[]tok) (string, error) {
	if p.engine == "sqlite" {
		return p.sqliteType(ts)
	}
	if len(*ts) == 0 || (*ts)[0].kind != tWord && (*ts)[0].kind != tName {
		return "", fmt.Errorf("%w (type %q)", ErrNotUnderstood, show(*ts))
	}
	start := *ts
	t := start[0]
	switch p.engine {
	case "postgres":
		return p.pgType(ts)
	case "mssql":
		*ts = start[1:]
		args, err := p.typeArgs(ts, "MAX")
		return quote(p.engine, t.text) + args, err
	case "mysql":
		lower := strings.ToLower(t.text)
		if t.kind != tWord || !mysqlTypes[lower] {
			return "", fmt.Errorf("%w (type %q)", ErrNotUnderstood, short(t.text))
		}
		*ts = start[1:]
		if eat(ts, "PRECISION") {
			lower += " precision"
		}
		args, err := p.typeArgs(ts, "")
		if eat(ts, "UNSIGNED") {
			args += " unsigned"
		}
		if eat(ts, "ZEROFILL") {
			args += " zerofill"
		}
		return lower + args, err
	}

	// Oracle
	*ts = start[1:]
	up := strings.ToUpper(t.text)
	switch {
	case t.kind == tWord && up == "TIMESTAMP":
		args, err := p.typeArgs(ts, "")
		if eat(ts, "WITH", "LOCAL", "TIME", "ZONE") {
			args += " WITH LOCAL TIME ZONE"
		} else if eat(ts, "WITH", "TIME", "ZONE") {
			args += " WITH TIME ZONE"
		}
		return up + args, err
	case t.kind == tWord && up == "INTERVAL":
		for _, f := range [][2]string{{"YEAR", "MONTH"}, {"DAY", "SECOND"}} {
			if eat(ts, f[0]) {
				a, err := p.typeArgs(ts, "")
				if err != nil || !eat(ts, "TO", f[1]) {
					break
				}
				b, err := p.typeArgs(ts, "")
				return "INTERVAL " + f[0] + a + " TO " + f[1] + b, err
			}
		}
		return "", fmt.Errorf("%w (type %q)", ErrNotUnderstood, show(start))
	case t.kind == tWord && up == "LONG" && eat(ts, "RAW"):
		return "LONG RAW", nil
	case t.kind == tWord && oracleTypes[up]:
		args, err := p.typeArgs(ts, "CHAR BYTE")
		return up + args, err
	}
	return quote(p.engine, t.text), nil
}

// typeArgs reads the optional (n), (n,m), ('a','b') after a type name. words are
// the extra words allowed in it.
func (p *parser) typeArgs(ts *[]tok, words string) (string, error) {
	if len(*ts) == 0 || !(*ts)[0].sym("(") {
		return "", nil
	}
	inner, rest, ok := inBrackets(*ts)
	if !ok {
		return "", fmt.Errorf("%w (type)", ErrNotUnderstood)
	}
	allowed := set(words)
	var out []string
	for _, a := range splitCommas(inner) {
		s := ""
		for i, t := range a {
			switch {
			case t.kind == tNumber, t.sym("-") && i == 0 && len(a) == 2, t.sym("*") && p.engine == "oracle":
				s += t.text
			case t.kind == tString && len(a) == 1 && p.engine == "mysql":
				s += writeString(p.engine, t)
			case t.kind == tWord && allowed[strings.ToUpper(t.text)]:
				if i > 0 {
					s += " "
				}
				s += strings.ToUpper(t.text)
			case p.engine == "postgres" && len(a) == 1 && (t.kind == tWord || t.kind == tName): // geometry(Point,4326)
				s += quote(p.engine, t.text)
			default:
				return "", fmt.Errorf("%w (type %q)", ErrNotUnderstood, show(inner))
			}
		}
		if s == "" {
			return "", fmt.Errorf("%w (type)", ErrNotUnderstood)
		}
		out = append(out, s)
	}
	*ts = rest
	return "(" + strings.Join(out, ",") + ")", nil
}

func (p *parser) pgType(ts *[]tok) (string, error) {
	start := *ts
	t := start[0]
	*ts = start[1:]
	lower := strings.ToLower(t.text)
	var name string
	var err error
	args := ""
	switch {
	case t.kind == tWord && (lower == "character" || lower == "bit") && eat(ts, "VARYING"):
		name = lower + " varying"
		args, err = p.typeArgs(ts, "")
	case t.kind == tWord && lower == "double" && eat(ts, "PRECISION"):
		name = "double precision"
	case t.kind == tWord && (lower == "timestamp" || lower == "time"):
		name = lower
		args, err = p.typeArgs(ts, "")
		if eat(ts, "WITH", "TIME", "ZONE") {
			args += " with time zone"
		} else if eat(ts, "WITHOUT", "TIME", "ZONE") {
			args += " without time zone"
		}
	case t.kind == tWord && lower == "interval":
		name = lower
		fields := set("YEAR MONTH DAY HOUR MINUTE SECOND")
		if len(*ts) > 0 && (*ts)[0].kind == tWord && fields[strings.ToUpper((*ts)[0].text)] {
			name += " " + strings.ToLower((*ts)[0].text)
			*ts = (*ts)[1:]
			if len(*ts) > 1 && (*ts)[0].is("TO") && fields[strings.ToUpper((*ts)[1].text)] {
				name += " to " + strings.ToLower((*ts)[1].text)
				*ts = (*ts)[2:]
			}
		}
		args, err = p.typeArgs(ts, "")
	case t.kind == tWord && pgKeywordTypes[lower]:
		name = lower
		args, err = p.typeArgs(ts, "")
	default:
		*ts = start
		q, ok := p.dotted(ts)
		if !ok {
			return "", fmt.Errorf("%w (type %q)", ErrNotUnderstood, show(start))
		}
		name = q
		args, err = p.typeArgs(ts, "")
	}
	if err != nil {
		return "", err
	}
	name += args
	for len(*ts) > 1 && (*ts)[0].sym("[") && (*ts)[1].sym("]") {
		name += "[]"
		*ts = (*ts)[2:]
	}
	return name, nil
}

// pgCastTypes are the built-in types a cast may name besides the types of the
// table's own columns.
var pgCastTypes = set(`"text" "varchar" "bpchar" "char" "name" "date" "json" "jsonb" "uuid" "bytea" "inet" "cidr" "macaddr" "money" "xml" "bit" "regconfig" "jsonpath"
	"tsvector" "tsquery" "int4range" "int8range" "numrange" "tsrange" "tstzrange" "daterange" "int2" "int4" "int8" "float4" "float8" "bool" "timestamptz" "timestamp" "interval"`)

var mssqlCastTypes = set(`[bit] [tinyint] [smallint] [int] [bigint] [decimal] [numeric] [money] [smallmoney] [float] [real] [date] [datetime] [datetime2] [smalldatetime] [datetimeoffset] [time]
	[char] [varchar] [nchar] [nvarchar] [binary] [varbinary] [uniqueidentifier] [xml] [sysname]`)

// castType is a type inside an expression: a cast can call code of the type, so only
// built-in types and the types of the table's own columns are accepted.
func (p *parser) castType(ts *[]tok) (string, error) {
	start := *ts
	typ, err := p.typeName(ts)
	if err != nil {
		return "", err
	}
	base := strings.TrimRight(typ, "[]")
	if i := strings.IndexByte(typ, '('); i > 0 {
		base = typ[:i]
	}
	ok := p.types[typ] || p.types[strings.TrimSuffix(typ, "[]")] || p.types[typ+"[]"]
	switch p.engine {
	case "postgres":
		ok = ok || !strings.HasPrefix(typ, `"`) || pgCastTypes[base]
	case "mssql":
		if i := strings.IndexByte(typ, ']'); i > 0 {
			base = strings.ToLower(typ[:i+1])
		}
		ok = ok || mssqlCastTypes[base]
	case "sqlite":
		ok = typ != ""
	}
	if !ok {
		return "", fmt.Errorf("type %q is not known here", show(start[:len(start)-len(*ts)]))
	}
	return typ, nil
}

var sqliteAfterType = set(`CONSTRAINT PRIMARY NOT NULL UNIQUE CHECK DEFAULT COLLATE REFERENCES GENERATED AS`)

// sqliteType: SQLite accepts any words as a type. They are written back only if they
// are plain words.
func (p *parser) sqliteType(ts *[]tok) (string, error) {
	var parts []string
	for len(*ts) > 0 {
		t := (*ts)[0]
		if t.kind != tWord && t.kind != tName && t.kind != tString || t.kind == tWord && sqliteAfterType[strings.ToUpper(t.text)] {
			break
		}
		w := []tok{{kind: tWord, text: t.text}}
		if _, ok := plainWord(&w); !ok || t.text == "" || sqliteAfterType[strings.ToUpper(t.text)] {
			return "", fmt.Errorf("%w (type %q)", ErrNotUnderstood, short(t.text))
		}
		parts = append(parts, t.text)
		*ts = (*ts)[1:]
	}
	if len(parts) == 0 {
		return "", nil
	}
	args, err := p.typeArgs(ts, "")
	return strings.Join(parts, " ") + args, err
}

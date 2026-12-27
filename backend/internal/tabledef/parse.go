// SPDX-License-Identifier: AGPL-3.0-only

package tabledef

import (
	"fmt"
	"strings"
)

type parser struct {
	engine  string
	t       *Table
	toks    []tok
	cols    map[string]string // how a column is written in an expression -> its name
	types   map[string]bool   // types of this table's columns, allowed in casts
	omitted []string
}

func (p *parser) leaveOut(what string, why error) {
	p.omitted = append(p.omitted, fmt.Sprintf("%s: %v", what, why))
}

// ---- small helpers on a token list ----

func words(ts []tok, ws ...string) bool {
	if len(ts) < len(ws) {
		return false
	}
	for i, w := range ws {
		if !ts[i].is(w) {
			return false
		}
	}
	return true
}

// eat removes the given words from the start of ts if they are there.
func eat(ts *[]tok, ws ...string) bool {
	if !words(*ts, ws...) {
		return false
	}
	*ts = (*ts)[len(ws):]
	return true
}

// inBrackets returns what is between the bracket ts starts with and its partner.
func inBrackets(ts []tok) (inner, rest []tok, ok bool) {
	if len(ts) == 0 || !ts[0].sym("(") {
		return nil, ts, false
	}
	depth := 0
	for i, t := range ts {
		if t.sym("(") {
			depth++
		} else if t.sym(")") {
			if depth--; depth == 0 {
				return ts[1:i], ts[i+1:], true
			}
		}
	}
	return nil, ts, false
}

func splitCommas(ts []tok) [][]tok {
	var out [][]tok
	depth, start := 0, 0
	for i, t := range ts {
		switch {
		case t.sym("(") || t.sym("["):
			depth++
		case t.sym(")") || t.sym("]"):
			depth--
		case t.sym(",") && depth == 0:
			out = append(out, ts[start:i])
			start = i + 1
		}
	}
	return append(out, ts[start:])
}

func show(ts []tok) string {
	var parts []string
	for _, t := range ts {
		switch t.kind {
		case tString:
			parts = append(parts, "'"+t.text+"'")
		default:
			parts = append(parts, t.text)
		}
	}
	return short(strings.Join(parts, " "))
}

func unknown(ts []tok) error { return fmt.Errorf("%q is not known here", show(ts)) }

// name takes a table, column or constraint name.
func (p *parser) name(ts *[]tok) (string, bool) {
	if len(*ts) == 0 {
		return "", false
	}
	t := (*ts)[0]
	n := t.text
	switch {
	case t.kind == tName, t.kind == tString && p.engine == "sqlite":
	case t.kind == tWord:
		n = p.fold(n)
	default:
		return "", false
	}
	if n == "" {
		return "", false
	}
	*ts = (*ts)[1:]
	return n, true
}

// fold gives an unquoted name the case the engine gives it.
func (p *parser) fold(w string) string {
	switch p.engine {
	case "postgres":
		return strings.ToLower(w)
	case "oracle":
		return strings.ToUpper(w)
	}
	return w
}

func (p *parser) nameList(ts *[]tok) ([]string, bool) {
	inner, rest, ok := inBrackets(*ts)
	if !ok {
		return nil, false
	}
	var out []string
	for _, part := range splitCommas(inner) {
		n, ok := p.name(&part)
		if !ok || len(part) > 0 {
			return nil, false
		}
		out = append(out, n)
	}
	*ts = rest
	return out, true
}

// ---- CREATE TABLE ----

func (p *parser) create() error {
	ts := p.toks
	if !eat(&ts, "CREATE") {
		return ErrNotUnderstood
	}
	_ = eat(&ts, "TEMP") || eat(&ts, "TEMPORARY")
	if !eat(&ts, "TABLE") {
		return ErrNotUnderstood
	}
	eat(&ts, "IF", "NOT", "EXISTS")
	if len(ts) == 0 || ts[0].kind != tTable || ts[0].text != "" {
		return ErrNotUnderstood
	}
	inner, rest, ok := inBrackets(ts[1:])
	if !ok {
		return ErrNotUnderstood
	}
	if err := p.options(rest); err != nil {
		return err
	}
	parts := splitCommas(inner)
	// The columns first: checks and keys refer to them.
	p.cols, p.types = map[string]string{}, map[string]bool{}
	type later struct {
		col  int
		toks []tok
	}
	var tails []later
	var cons [][]tok
	for _, part := range parts {
		if len(part) == 0 {
			return ErrNotUnderstood
		}
		if isConstraint(part) {
			cons = append(cons, part)
			continue
		}
		n, ok := p.name(&part)
		if !ok {
			return fmt.Errorf("%w (%q)", ErrNotUnderstood, show(part))
		}
		typ, err := p.typeName(&part)
		if err != nil {
			return fmt.Errorf("column %s: %w", n, err)
		}
		if _, dup := p.cols[p.key(n)]; dup {
			return fmt.Errorf("%w (column %s twice)", ErrNotUnderstood, n)
		}
		p.cols[p.key(n)] = n
		p.types[typ] = true
		p.t.Columns = append(p.t.Columns, Column{Name: n, Type: typ})
		tails = append(tails, later{len(p.t.Columns) - 1, part})
	}
	if len(p.t.Columns) == 0 {
		return ErrNotUnderstood
	}
	for _, l := range tails {
		p.column(&p.t.Columns[l.col], l.toks)
	}
	for _, c := range cons {
		p.constraints(c)
	}
	return nil
}

// key is how a column is looked up: PostgreSQL and Oracle tell "A" from "a".
func (p *parser) key(name string) string {
	if p.engine == "postgres" || p.engine == "oracle" {
		return name
	}
	return strings.ToLower(name)
}

func (p *parser) options(ts []tok) error {
	switch p.engine {
	case "mysql":
		if len(ts) == 3 && ts[0].is("ENGINE") && ts[1].sym("=") && ts[2].is("InnoDB") {
			ts = nil
		}
		p.t.options = " ENGINE=InnoDB"
	case "sqlite":
		for _, part := range splitCommas(ts) {
			switch {
			case len(part) == 0 && len(ts) == 0:
			case len(part) == 2 && words(part, "WITHOUT", "ROWID"):
				p.t.options += ", WITHOUT ROWID"
			case len(part) == 1 && part[0].is("STRICT"):
				p.t.options += ", STRICT"
			default:
				return fmt.Errorf("%w (%q)", ErrNotUnderstood, show(ts))
			}
		}
		p.t.options = strings.Replace(p.t.options, ",", "", 1)
		return nil
	}
	if len(ts) > 0 {
		return fmt.Errorf("%w (%q)", ErrNotUnderstood, show(ts))
	}
	return nil
}

func isConstraint(ts []tok) bool {
	for _, w := range []string{"CONSTRAINT", "UNIQUE", "CHECK"} {
		if words(ts, w) {
			return true
		}
	}
	return words(ts, "PRIMARY", "KEY") || words(ts, "FOREIGN", "KEY")
}

// column reads what follows the name and type of a column.
func (p *parser) column(c *Column, ts []tok) {
	if p.engine == "sqlite" {
		p.sqliteColumn(c, ts)
		return
	}
	label := "column " + c.Name
	var attrs []string
	add := func(s string) { attrs = append(attrs, s) }
	defer func() { c.Attributes = strings.Join(attrs, " ") }()

	if p.engine == "mysql" && eat(&ts, "CHARACTER", "SET") {
		if w, ok := plainWord(&ts); ok {
			add("CHARACTER SET " + w)
		}
	}
	if (p.engine == "mysql" || p.engine == "mssql") && eat(&ts, "COLLATE") {
		if w, ok := plainWord(&ts); ok {
			add("COLLATE " + w)
		}
	}
	// Where NOT NULL comes last, take it off first: a default may contain anything.
	null := ""
	if p.engine != "mysql" {
		n := len(ts)
		switch {
		case n >= 2 && words(ts[n-2:], "NOT", "NULL") && !(n >= 3 && ts[n-3].is("IS")):
			null, ts = "NOT NULL", ts[:n-2]
		case p.engine == "mssql" && n >= 1 && ts[n-1].is("NULL"):
			null, ts = "NULL", ts[:n-1]
		}
	} else if eat(&ts, "NOT", "NULL") {
		add("NOT NULL")
	} else if eat(&ts, "NULL") {
		add("NULL")
	}

	switch {
	case p.engine != "mysql" && p.engine != "mssql" && eat(&ts, "GENERATED", "BY", "DEFAULT", "AS", "IDENTITY"):
		add("GENERATED BY DEFAULT AS IDENTITY")
	case p.engine == "mssql" && words(ts, "IDENTITY"):
		inner, rest, ok := inBrackets(ts[1:])
		args, err := numberArgs(inner)
		if !ok || err != nil || len(args) != 2 {
			p.leaveOut(label, unknown(ts))
			ts = nil
			break
		}
		add("IDENTITY(" + strings.Join(args, ",") + ")")
		ts = rest
	case eat(&ts, "DEFAULT"):
		def := ts
		ts = nil
		if p.engine == "mysql" {
			depth := 0
			for i, t := range def {
				if t.sym("(") {
					depth++
				} else if t.sym(")") {
					depth--
				} else if depth == 0 && i > 0 && (t.is("ON") || t.is("AUTO_INCREMENT")) {
					def, ts = def[:i], def[i:]
					break
				}
			}
			// information_schema gives the default of a BIT column as the text b'101'
			if len(def) == 1 && def[0].kind == tString && strings.HasPrefix(c.Type, "bit") {
				if bits, err := lex("mysql", def[0].text); err == nil && len(bits) == 1 && bits[0].kind == tNumber {
					def = bits
				}
			}
		}
		if e, err := p.defaultValue(def); err != nil {
			p.leaveOut("default of "+label, err)
		} else {
			add("DEFAULT " + e)
		}
	}
	if p.engine == "mysql" {
		if words(ts, "ON", "UPDATE") {
			rest := ts[2:]
			if n := now(rest); n > 0 {
				e, _ := p.expression(rest[:n])
				add("ON UPDATE " + e)
				ts = rest[n:]
			}
		}
		if eat(&ts, "AUTO_INCREMENT") {
			add("AUTO_INCREMENT")
		}
	}
	if len(ts) > 0 {
		p.leaveOut(label, unknown(ts))
	}
	if null != "" {
		add(null)
	}
}

// now returns how many tokens at the start of ts are CURRENT_TIMESTAMP, with or
// without a precision.
func now(ts []tok) int {
	if len(ts) == 0 || !ts[0].is("CURRENT_TIMESTAMP") {
		return 0
	}
	if inner, _, ok := inBrackets(ts[1:]); ok && (len(inner) == 0 || len(inner) == 1 && inner[0].kind == tNumber) {
		return 3 + len(inner)
	}
	return 1
}

// plainWord takes a name that cannot be quoted, such as a character set or a collation.
func plainWord(ts *[]tok) (string, bool) {
	if len(*ts) == 0 || (*ts)[0].kind != tWord {
		return "", false
	}
	w := (*ts)[0].text
	for _, c := range w {
		if c != '_' && !isASCIILetter(c) && !(c >= '0' && c <= '9') {
			return "", false
		}
	}
	*ts = (*ts)[1:]
	return w, true
}

// sqliteColumn reads column constraints as people write them.
func (p *parser) sqliteColumn(c *Column, ts []tok) {
	label := "column " + c.Name
	var attrs []string
	defer func() { c.Attributes = strings.Join(attrs, " ") }()
	for len(ts) > 0 {
		conName := ""
		if eat(&ts, "CONSTRAINT") {
			conName, _ = p.name(&ts)
		}
		add := func(s string) { attrs = append(attrs, p.t.named(conName)+s) }
		switch {
		case eat(&ts, "PRIMARY", "KEY"):
			s := "PRIMARY KEY"
			if eat(&ts, "ASC") {
				s += " ASC"
			} else if eat(&ts, "DESC") {
				s += " DESC"
			}
			s += conflict(&ts)
			if eat(&ts, "AUTOINCREMENT") {
				s += " AUTOINCREMENT"
			}
			add(s)
		case eat(&ts, "NOT", "NULL"):
			add("NOT NULL" + conflict(&ts))
		case eat(&ts, "NULL"):
			conflict(&ts)
		case eat(&ts, "UNIQUE"):
			add("UNIQUE" + conflict(&ts))
		case eat(&ts, "COLLATE"):
			n, ok := p.name(&ts)
			if !ok {
				p.leaveOut(label, unknown(ts))
				return
			}
			add("COLLATE " + quote(p.engine, n))
		case words(ts, "CHECK"):
			inner, rest, ok := inBrackets(ts[1:])
			if !ok {
				p.leaveOut(label, unknown(ts))
				return
			}
			ts = rest
			if e, err := p.expression(inner); err != nil {
				p.leaveOut("check of "+label, err)
			} else {
				add("CHECK (" + e + ")")
			}
		case eat(&ts, "DEFAULT"):
			n := 1
			if inner, _, ok := inBrackets(ts); ok {
				n = len(inner) + 2
			} else if len(ts) > 1 && (ts[0].sym("-") || ts[0].sym("+")) {
				n = 2
			}
			if len(ts) < n {
				p.leaveOut(label, unknown(ts))
				return
			}
			def := ts[:n]
			ts = ts[n:]
			if n == 1 && (def[0].kind == tName || def[0].kind == tWord && !isConstant(def[0].text)) {
				def = []tok{{kind: tString, text: def[0].text}} // SQLite takes a bare word as text
			}
			if e, err := p.defaultValue(def); err != nil {
				p.leaveOut("default of "+label, err)
			} else {
				add("DEFAULT " + e)
			}
		case words(ts, "REFERENCES"):
			fk, rest, err := p.references(ts)
			if err != nil {
				p.leaveOut("foreign key of "+label, err)
				return
			}
			ts = rest
			fk.Name, fk.Columns = conName, []string{c.Name}
			p.t.ForeignKeys = append(p.t.ForeignKeys, fk)
		case words(ts, "GENERATED", "ALWAYS", "AS"), words(ts, "AS"):
			eat(&ts, "GENERATED", "ALWAYS")
			inner, rest, ok := inBrackets(ts[1:])
			if !ok {
				p.leaveOut(label, unknown(ts))
				return
			}
			e, err := p.expression(inner)
			if err != nil {
				p.leaveOut("calculation of "+label+" (it becomes a plain column)", err)
			} else {
				attrs = append(attrs, "GENERATED ALWAYS AS ("+e+")")
			}
			ts = rest
			if eat(&ts, "STORED") && err == nil {
				attrs = append(attrs, "STORED")
			} else {
				eat(&ts, "VIRTUAL")
			}
		default:
			p.leaveOut(label, unknown(ts))
			return
		}
	}
}

func conflict(ts *[]tok) string {
	for _, a := range []string{"ROLLBACK", "ABORT", "FAIL", "IGNORE", "REPLACE"} {
		if eat(ts, "ON", "CONFLICT", a) {
			return " ON CONFLICT " + a
		}
	}
	return ""
}

// constraints reads one table constraint. SQLite also allows several without a comma.
func (p *parser) constraints(ts []tok) {
	for len(ts) > 0 {
		label, name := "constraint", ""
		if eat(&ts, "CONSTRAINT") {
			n, ok := p.name(&ts)
			if !ok {
				p.leaveOut(label, unknown(ts))
				return
			}
			name, label = n, "constraint "+n
		}
		add := func(body string) { p.t.Constraints = append(p.t.Constraints, Constraint{Name: name, Body: body}) }
		switch {
		case words(ts, "PRIMARY", "KEY"), words(ts, "UNIQUE"):
			body, rest, err := p.keyConstraint(ts, &name)
			if err != nil {
				p.leaveOut(label, err)
				return
			}
			add(body)
			ts = rest
		case words(ts, "CHECK"):
			inner, rest, ok := inBrackets(ts[1:])
			if !ok {
				p.leaveOut(label, unknown(ts))
				return
			}
			e, err := p.expression(inner)
			if err != nil {
				p.leaveOut("check "+name, err)
			} else {
				body := "CHECK (" + e + ")"
				if p.engine == "postgres" {
					if eat(&rest, "NO", "INHERIT") {
						body += " NO INHERIT"
					}
					if eat(&rest, "NOT", "VALID") {
						body += " NOT VALID"
					}
				}
				add(body)
			}
			ts = rest
		case p.engine == "sqlite" && eat(&ts, "FOREIGN", "KEY"):
			cols, ok := p.nameList(&ts)
			if !ok {
				p.leaveOut(label, unknown(ts))
				return
			}
			fk, rest, err := p.references(ts)
			if err != nil {
				p.leaveOut(label, err)
				return
			}
			fk.Name, fk.Columns = name, cols
			p.t.ForeignKeys = append(p.t.ForeignKeys, fk)
			ts = rest
		default:
			p.leaveOut(label, unknown(ts))
			return
		}
		if len(ts) > 0 && (p.engine != "sqlite" || !isConstraint(ts)) {
			p.leaveOut(label+" (its last part)", unknown(ts))
			return
		}
	}
}

func (p *parser) keyConstraint(ts []tok, name *string) (string, []tok, error) {
	body := "PRIMARY KEY"
	if !eat(&ts, "PRIMARY", "KEY") {
		eat(&ts, "UNIQUE")
		body = "UNIQUE"
		if p.engine == "mysql" && eat(&ts, "KEY") {
			n, ok := p.name(&ts)
			if !ok {
				return "", ts, unknown(ts)
			}
			*name = n
		}
		if p.engine == "postgres" && eat(&ts, "NULLS", "NOT", "DISTINCT") {
			body += " NULLS NOT DISTINCT"
		}
	}
	if p.engine == "mssql" {
		if eat(&ts, "CLUSTERED") {
			body += " CLUSTERED"
		} else if eat(&ts, "NONCLUSTERED") {
			body += " NONCLUSTERED"
		}
	}
	inner, rest, ok := inBrackets(ts)
	if !ok {
		return "", ts, unknown(ts)
	}
	if n := len(inner); p.engine == "sqlite" && n > 0 && inner[n-1].is("AUTOINCREMENT") {
		inner = inner[:n-1]
		if len(inner) != 1 {
			return "", ts, unknown(ts)
		}
		c, ok := p.columnName(inner[0])
		if !ok {
			return "", ts, unknown(inner)
		}
		return body + " (" + c + " AUTOINCREMENT)" + conflict(&rest), rest, nil
	}
	list, err := p.elements(inner, false)
	if err != nil {
		return "", ts, err
	}
	body += " (" + list + ")"
	switch p.engine {
	case "sqlite":
		body += conflict(&rest)
	case "postgres":
		if eat(&rest, "INCLUDE") {
			cols, ok := p.nameList(&rest)
			if !ok {
				return "", ts, unknown(rest)
			}
			body += " INCLUDE (" + quoteList(p.engine, cols) + ")"
		}
		body += deferrable(&rest)
	}
	return body, rest, nil
}

func deferrable(ts *[]tok) string {
	s := ""
	if eat(ts, "NOT", "DEFERRABLE") {
		s = " NOT DEFERRABLE"
	} else if eat(ts, "DEFERRABLE") {
		s = " DEFERRABLE"
	}
	if s != "" {
		if eat(ts, "INITIALLY", "DEFERRED") {
			s += " INITIALLY DEFERRED"
		} else if eat(ts, "INITIALLY", "IMMEDIATE") {
			s += " INITIALLY IMMEDIATE"
		}
	}
	return s
}

// references reads REFERENCES table (columns) and the actions after it.
func (p *parser) references(ts []tok) (ForeignKey, []tok, error) {
	var f ForeignKey
	start := ts
	if !eat(&ts, "REFERENCES") || len(ts) == 0 {
		return f, start, unknown(start)
	}
	if ts[0].kind == tTable {
		f.Table = ts[0].text
		ts = ts[1:]
	} else if p.engine == "sqlite" {
		n, ok := p.name(&ts)
		if !ok {
			return f, start, unknown(start)
		}
		f.Table = n
	} else {
		return f, start, unknown(start)
	}
	if len(ts) > 0 && ts[0].sym("(") {
		refs, ok := p.nameList(&ts)
		if !ok {
			return f, start, unknown(ts)
		}
		f.Refs = refs
	}
	for {
		switch {
		case words(ts, "ON", "DELETE"), words(ts, "ON", "UPDATE"):
			act := " ON " + strings.ToUpper(ts[1].text)
			ts = ts[2:]
			switch {
			case eat(&ts, "NO", "ACTION"):
				act += " NO ACTION"
			case eat(&ts, "RESTRICT"):
				act += " RESTRICT"
			case eat(&ts, "CASCADE"):
				act += " CASCADE"
			case eat(&ts, "SET", "NULL"):
				act += " SET NULL"
			case eat(&ts, "SET", "DEFAULT"):
				act += " SET DEFAULT"
			default:
				return f, start, unknown(ts)
			}
			f.Actions += act
		case p.engine == "sqlite" && (words(ts, "DEFERRABLE") || words(ts, "NOT", "DEFERRABLE")):
			f.Actions += deferrable(&ts)
		case p.engine == "sqlite" && (eat(&ts, "MATCH", "SIMPLE") || eat(&ts, "MATCH", "FULL") || eat(&ts, "MATCH", "PARTIAL")):
			// SQLite reads it and does nothing with it
		default:
			return f, ts, nil
		}
	}
}

// ---- after the load ----

func (p *parser) after() error {
	ts := p.toks
	if eat(&ts, "ALTER", "TABLE") {
		if len(ts) == 0 || ts[0].kind != tTable || ts[0].text != "" {
			return ErrNotUnderstood
		}
		ts = ts[1:]
		if p.engine == "oracle" && eat(&ts, "MODIFY") {
			c, ok := p.name(&ts)
			if !ok || p.cols[p.key(c)] == "" || !eat(&ts, "GENERATED", "BY", "DEFAULT", "AS", "IDENTITY") {
				return unknown(ts)
			}
			inner, rest, ok := inBrackets(ts)
			if !ok || len(rest) > 0 || len(inner) != 4 || !words(inner, "START", "WITH", "LIMIT", "VALUE") {
				return unknown(ts)
			}
			p.t.limitCols = append(p.t.limitCols, c)
			return nil
		}
		if !eat(&ts, "ADD", "CONSTRAINT") {
			return unknown(ts)
		}
		name, ok := p.name(&ts)
		if !ok || !eat(&ts, "FOREIGN", "KEY") {
			return unknown(ts)
		}
		cols, ok := p.nameList(&ts)
		if !ok {
			return unknown(ts)
		}
		f, rest, err := p.references(ts)
		if err != nil {
			return err
		}
		if len(rest) > 0 {
			return unknown(rest)
		}
		f.Name, f.Columns = name, cols
		p.t.ForeignKeys = append(p.t.ForeignKeys, f)
		return nil
	}

	if !eat(&ts, "CREATE") {
		return unknown(ts)
	}
	var ix Index
	for _, k := range []string{"UNIQUE", "FULLTEXT", "CLUSTERED", "NONCLUSTERED"} {
		if eat(&ts, k) {
			ix.Kind += k + " "
		}
	}
	if !eat(&ts, "INDEX") {
		return unknown(ts)
	}
	eat(&ts, "IF", "NOT", "EXISTS")
	var ok bool
	if ix.Name, ok = p.name(&ts); !ok {
		return unknown(ts)
	}
	if p.engine == "sqlite" && len(ts) > 1 && ts[0].sym(".") { // main.name
		ts = ts[1:]
		if ix.Name, ok = p.name(&ts); !ok {
			return unknown(ts)
		}
	}
	if !eat(&ts, "ON") {
		return unknown(ts)
	}
	eat(&ts, "ONLY")
	if len(ts) == 0 || ts[0].kind != tTable || ts[0].text != "" {
		return unknown(ts)
	}
	ts = ts[1:]
	if p.engine == "postgres" && eat(&ts, "USING") {
		m, ok := plainWord(&ts)
		if !ok || !pgIndexMethods[m] {
			return fmt.Errorf("index method %q is not known", m)
		}
		ix.Using = " USING " + m
	}
	inner, ts, ok := inBrackets(ts)
	if !ok {
		return unknown(ts)
	}
	var err error
	if ix.Elements, err = p.elements(inner, true); err != nil {
		return err
	}
	if (p.engine == "postgres" || p.engine == "mssql") && eat(&ts, "INCLUDE") {
		cols, ok := p.nameList(&ts)
		if !ok {
			return unknown(ts)
		}
		ix.Tail += " INCLUDE (" + quoteList(p.engine, cols) + ")"
	}
	if p.engine == "postgres" {
		if eat(&ts, "NULLS", "NOT", "DISTINCT") {
			ix.Tail += " NULLS NOT DISTINCT"
		}
		if eat(&ts, "WITH") { // storage settings are not carried over
			_, ts, _ = inBrackets(ts)
		}
	}
	if eat(&ts, "WHERE") {
		e, err := p.expression(ts)
		if err != nil {
			return err
		}
		if p.engine == "mssql" { // a filter does not allow brackets around it
			ix.Tail += " WHERE " + e
		} else {
			ix.Tail += " WHERE (" + e + ")"
		}
		ts = nil
	}
	if len(ts) > 0 {
		return unknown(ts)
	}
	p.t.Indexes = append(p.t.Indexes, ix)
	return nil
}

var pgIndexMethods = map[string]bool{"btree": true, "hash": true, "gin": true, "gist": true, "brin": true, "spgist": true}

func (p *parser) columnName(t tok) (string, bool) {
	if t.kind != tName && t.kind != tWord && !(t.kind == tString && p.engine == "sqlite") {
		return "", false
	}
	n := t.text
	if t.kind == tWord {
		n = p.fold(n)
	}
	n, ok := p.cols[p.key(n)]
	return quote(p.engine, n), ok
}

// elements reads the columns of a key or index: a column or (in an index) an
// expression, then collation, operator class and order.
func (p *parser) elements(ts []tok, expressions bool) (string, error) {
	var out []string
	for _, el := range splitCommas(ts) {
		if len(el) == 0 {
			return "", unknown(ts)
		}
		all := el
		s, isCol := p.columnName(el[0])
		call := len(el) > 1 && el[1].sym("(")
		switch {
		case isCol && call && p.engine == "mysql": // the first n characters
			inner, rest, _ := inBrackets(el[1:])
			args, err := numberArgs(inner)
			if err != nil || len(args) != 1 {
				return "", unknown(all)
			}
			s += "(" + args[0] + ")"
			el = rest
		case isCol && !call:
			el = el[1:]
		case expressions:
			// Everything up to the words that may follow an expression.
			n, depth := len(el), 0
			for i, t := range el {
				if t.sym("(") {
					depth++
				} else if t.sym(")") {
					depth--
				}
				if depth == 0 && (t.sym(")") || i > 0) && i+1 < len(el) && (p.engine == "postgres" && t.sym(")") || el[i+1].is("COLLATE") || el[i+1].is("ASC") || el[i+1].is("DESC")) {
					n = i + 1
					break
				}
			}
			e, err := p.expression(el[:n])
			if err != nil {
				return "", err
			}
			s = "(" + e + ")"
			el = el[n:]
		default:
			return "", unknown(all)
		}
		if eat(&el, "COLLATE") {
			q, ok := p.dotted(&el)
			if !ok {
				return "", unknown(all)
			}
			s += " COLLATE " + q
		}
		if p.engine == "postgres" && len(el) > 0 && !el[0].is("ASC") && !el[0].is("DESC") && !el[0].is("NULLS") {
			q, ok := p.dotted(&el) // operator class
			if !ok {
				return "", unknown(all)
			}
			s += " " + q
		}
		if eat(&el, "ASC") {
			s += " ASC"
		} else if eat(&el, "DESC") {
			s += " DESC"
		}
		if eat(&el, "NULLS", "FIRST") {
			s += " NULLS FIRST"
		} else if eat(&el, "NULLS", "LAST") {
			s += " NULLS LAST"
		}
		if len(el) > 0 {
			return "", unknown(all)
		}
		out = append(out, s)
	}
	return strings.Join(out, ", "), nil
}

// dotted takes a name with an optional schema and quotes it.
func (p *parser) dotted(ts *[]tok) (string, bool) {
	n, ok := p.name(ts)
	if !ok {
		return "", false
	}
	q := quote(p.engine, n)
	if len(*ts) > 1 && (*ts)[0].sym(".") {
		*ts = (*ts)[1:]
		if n, ok = p.name(ts); !ok {
			return "", false
		}
		q += "." + quote(p.engine, n)
	}
	return q, true
}

func numberArgs(ts []tok) ([]string, error) {
	var out []string
	for _, a := range splitCommas(ts) {
		sign := ""
		if len(a) == 2 && a[0].sym("-") {
			sign, a = "-", a[1:]
		}
		if len(a) != 1 || a[0].kind != tNumber {
			return nil, unknown(ts)
		}
		out = append(out, sign+a[0].text)
	}
	return out, nil
}

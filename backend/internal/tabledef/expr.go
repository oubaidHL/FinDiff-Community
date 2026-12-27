// SPDX-License-Identifier: AGPL-3.0-only

package tabledef

import (
	"fmt"
	"strings"
)

func set(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

// functions are the only ones a definition may call: built into the engine, without
// side effects, and not slow or large on purpose. Everything else is left out and named.
var functions = map[string]map[string]bool{
	"postgres": set(`now clock_timestamp statement_timestamp transaction_timestamp timezone gen_random_uuid uuid_generate_v4 uuidv4 uuidv7
		length char_length character_length octet_length lower upper initcap btrim ltrim rtrim trim substr substring left right strpos position replace split_part concat starts_with reverse md5
		regexp_replace regexp_like coalesce nullif greatest least abs round floor ceil ceiling mod sign trunc power sqrt
		date_trunc date_part extract date make_date isfinite age to_tsvector setweight
		jsonb_typeof json_typeof jsonb_build_object jsonb_build_array json_build_object json_build_array jsonb_array_length json_array_length
		array_length cardinality array_position num_nulls num_nonnulls`),
	"mysql": set(`now current_timestamp localtime localtimestamp curdate curtime current_date current_time utc_timestamp utc_date utc_time unix_timestamp uuid uuid_to_bin
		json_array json_object rand lower upper trim length char_length concat coalesce ifnull nullif abs round floor ceiling ceil mod greatest least year month date time`),
	"mssql": set(`getdate getutcdate sysdatetime sysutcdatetime sysdatetimeoffset newid newsequentialid convert cast try_convert try_cast
		len datalength lower upper ltrim rtrim trim isnull coalesce nullif abs round floor ceiling sign year month day datepart datename datediff dateadd eomonth datefromparts
		charindex patindex substring left right replace reverse concat isnumeric isdate isjson json_value user_name suser_sname suser_name original_login host_name app_name`),
	"oracle": set(`sys_guid trunc to_date to_timestamp to_timestamp_tz to_char to_number nvl nvl2 coalesce nullif decode greatest least lower upper initcap length lengthb substr instr trim ltrim rtrim replace
		round mod abs sign floor ceil power regexp_like regexp_replace regexp_instr add_months last_day extract sys_context sys_extract_utc empty_clob empty_blob numtodsinterval numtoyminterval hextoraw`),
	"sqlite": set(`date time datetime julianday strftime unixepoch lower upper length trim ltrim rtrim abs round coalesce ifnull nullif iif substr substring instr replace random randomblob
		hex typeof min max json_valid json json_type json_extract json_array json_object json_array_length glob like printf format quote char unicode cast`),
}

// constants are values written as a word. true: may be followed by a precision in brackets.
var constants = map[string]map[string]bool{
	"postgres": {"CURRENT_TIMESTAMP": true, "CURRENT_TIME": true, "LOCALTIMESTAMP": true, "LOCALTIME": true, "CURRENT_DATE": false, "CURRENT_USER": false, "SESSION_USER": false, "USER": false},
	"mysql":    {"CURRENT_TIMESTAMP": true, "CURRENT_DATE": false, "CURRENT_TIME": true, "LOCALTIMESTAMP": true, "LOCALTIME": true},
	"mssql":    {"CURRENT_TIMESTAMP": false, "CURRENT_USER": false, "SESSION_USER": false, "SYSTEM_USER": false, "USER": false},
	"oracle":   {"SYSDATE": false, "SYSTIMESTAMP": true, "CURRENT_DATE": false, "CURRENT_TIMESTAMP": true, "LOCALTIMESTAMP": true, "USER": false, "UID": false},
	"sqlite":   {"CURRENT_TIMESTAMP": false, "CURRENT_DATE": false, "CURRENT_TIME": false},
}

func isConstant(w string) bool {
	switch strings.ToUpper(w) {
	case "NULL", "TRUE", "FALSE", "CURRENT_TIMESTAMP", "CURRENT_DATE", "CURRENT_TIME":
		return true
	}
	return false
}

// operatorWords can stand in an expression. None of them can start a statement.
var operatorWords = set(`AND OR NOT NULL IS IN LIKE BETWEEN CASE WHEN THEN ELSE END ESCAPE TRUE FALSE DISTINCT FROM ANY ALL SOME`)

// contextWords are operators only in some places or engines; where a column has
// that name, the column is meant.
var contextWords = map[string]map[string]bool{
	"postgres": set(`ILIKE SIMILAR TO SYMMETRIC ISNULL NOTNULL UNKNOWN AT TIME ZONE BOTH LEADING TRAILING FOR ARRAY DOCUMENT NORMALIZED`),
	"mysql":    set(`REGEXP RLIKE DIV MOD XOR BINARY BOTH LEADING TRAILING UNKNOWN`),
	"mssql":    set(`AT TIME ZONE`),
	"oracle":   set(`LIKEC MOD JSON STRICT LAX AT TIME ZONE BOTH LEADING TRAILING DATE TIMESTAMP INTERVAL PRIOR`),
	"sqlite":   set(`GLOB REGEXP MATCH ISNULL NOTNULL`),
}

var unitWords = set(`YEAR MONTH DAY HOUR MINUTE SECOND QUARTER WEEK WEEKDAY DAYOFYEAR MILLISECOND MICROSECOND NANOSECOND ISO_WEEK DOW DOY ISODOW ISOYEAR EPOCH CENTURY DECADE TIMEZONE
	YY YYYY MM DD DY WK DW HH MI SS MS`)

// unitFunctions take a unit such as DAY as their first argument.
var unitFunctions = set(`EXTRACT DATEPART DATENAME DATEDIFF DATEADD`)

func (p *parser) defaultValue(ts []tok) (string, error) {
	cols := p.cols
	p.cols = nil // a default cannot refer to a column
	defer func() { p.cols = cols }()
	e, err := p.expression(ts)
	if err != nil {
		return "", err
	}
	// A plain value, a constant or a single call stays bare; anything else gets
	// brackets, so that it ends where it should.
	plain := len(ts) == 1 || len(ts) == 2 && (ts[0].sym("-") || ts[0].sym("+"))
	if len(ts) > 1 && ts[0].kind == tWord {
		_, rest, ok := inBrackets(ts[1:])
		plain = plain || ok && len(rest) == 0 && !(p.engine == "mysql" && now(ts) == 0 && !ts[0].is("NOW")) && p.engine != "sqlite"
	}
	if _, rest, ok := inBrackets(ts); ok && len(rest) == 0 {
		plain = true
	}
	if !plain {
		e = "(" + e + ")"
	}
	return e, nil
}

// expression checks an expression word by word and writes it again. The order of
// the words is kept, so precedence stays what it was; brackets must match, so the
// result cannot end the statement it is put in.
func (p *parser) expression(ts []tok) (string, error) {
	if len(ts) == 0 {
		return "", fmt.Errorf("it is empty")
	}
	var b strings.Builder
	put := func(s string) {
		if b.Len() > 0 && !strings.HasSuffix(b.String(), "(") && s != "," && s != ")" {
			b.WriteByte(' ')
		}
		b.WriteString(s)
	}
	var open []string
	for i := 0; i < len(ts); i++ {
		t := ts[i]
		call := i+1 < len(ts) && ts[i+1].sym("(")
		next := func(w string) bool { return i+1 < len(ts) && ts[i+1].is(w) }
		beforeString := i+1 < len(ts) && ts[i+1].kind == tString
		afterValue := i > 0 && (ts[i-1].kind == tString || ts[i-1].kind == tNumber)
		switch t.kind {
		case tString:
			put(writeString(p.engine, t))
		case tNumber:
			put(t.text)
		case tSymbol:
			switch t.text {
			case "(", "[":
				open = append(open, t.text)
				put(t.text)
			case ")", "]":
				want := "("
				if t.text == "]" {
					want = "["
				}
				if len(open) == 0 || open[len(open)-1] != want {
					return "", unknown(ts)
				}
				open = open[:len(open)-1]
				put(t.text)
			case "::":
				if p.engine != "postgres" {
					return "", unknown(ts)
				}
				rest := ts[i+1:]
				typ, err := p.castType(&rest)
				if err != nil {
					return "", err
				}
				b.WriteString("::" + typ)
				i = len(ts) - len(rest) - 1
			case ".":
				return "", unknown(ts)
			default:
				put(t.text)
			}
		case tName:
			lower := strings.ToLower(t.text)
			if q, ok := p.columnName(t); ok && !call {
				put(q)
			} else if call && p.engine == "postgres" && functions["postgres"][t.text] { // printed as "left"(...)
				put(quote(p.engine, t.text))
			} else if p.engine == "sqlite" && !call { // SQLite takes an unknown name in quotes as text
				put(writeString(p.engine, tok{text: t.text}))
			} else if call {
				return "", fmt.Errorf("function %s is not on the list of known ones", short(lower))
			} else {
				return "", fmt.Errorf("%q is not a column of the table", short(t.text))
			}
		case tWord:
			up := strings.ToUpper(t.text)
			precision, constant := constants[p.engine][up]
			switch {
			case operatorWords[up]:
				put(up)
			case p.engine == "postgres" && up == "ARRAY" && i+1 < len(ts) && ts[i+1].sym("["):
				put("ARRAY")
			case afterValue && unitWords[up] && p.engine == "oracle": // INTERVAL '1' DAY
				put(up)
			case up == "COLLATE":
				rest := ts[i+1:]
				var c string
				var ok bool
				if p.engine == "mssql" || p.engine == "mysql" {
					c, ok = plainWord(&rest)
				} else {
					c, ok = p.dotted(&rest)
				}
				if !ok {
					return "", unknown(ts)
				}
				put("COLLATE " + c)
				i = len(ts) - len(rest) - 1
			case call && functions[p.engine][strings.ToLower(up)]:
				inner, rest, ok := inBrackets(ts[i+1:])
				if !ok {
					return "", unknown(ts)
				}
				args, err := p.arguments(up, inner)
				if err != nil {
					return "", err
				}
				fn := strings.ToLower(up)
				if fn == "uuid_generate_v4" { // from an extension; this one is built in and does the same
					fn = "gen_random_uuid"
				}
				put(fn + "(" + args + ")")
				i = len(ts) - len(rest) - 1
			case constant && call:
				inner, rest, ok := inBrackets(ts[i+1:])
				if !ok || len(inner) > 1 || len(inner) == 1 && (!precision || inner[0].kind != tNumber) {
					return "", unknown(ts)
				}
				if len(inner) == 1 {
					up += "(" + inner[0].text + ")"
				}
				put(up)
				i = len(ts) - len(rest) - 1
			case p.engine == "oracle" && beforeString && (up == "DATE" || up == "TIMESTAMP" || up == "INTERVAL"),
				up == "AT" && next("TIME"), up == "TIME" && next("ZONE"), up == "ZONE" && i > 0 && ts[i-1].is("TIME"):
				if !contextWords[p.engine][up] {
					return "", unknown(ts)
				}
				put(up)
			default:
				if q, ok := p.columnName(t); ok && !call {
					put(q)
				} else if constant {
					put(up)
				} else if contextWords[p.engine][up] {
					put(up)
				} else if call {
					return "", fmt.Errorf("function %s is not on the list of known ones", short(t.text))
				} else {
					return "", fmt.Errorf("%q is not known here", short(t.text))
				}
			}
		default:
			return "", unknown(ts)
		}
	}
	if len(open) > 0 {
		return "", unknown(ts)
	}
	return b.String(), nil
}

// arguments writes what is between the brackets of a call. A few functions take a
// type or a unit instead of an expression.
func (p *parser) arguments(fn string, ts []tok) (string, error) {
	if len(ts) == 0 {
		return "", nil
	}
	switch {
	case unitFunctions[fn] && ts[0].kind == tWord && unitWords[strings.ToUpper(ts[0].text)]:
		if len(ts) < 2 {
			return "", unknown(ts)
		}
		rest, err := p.expressionAfterUnit(ts[1:])
		return strings.ToUpper(ts[0].text) + rest, err
	case fn == "CONVERT" || fn == "TRY_CONVERT":
		typ, err := p.castType(&ts)
		if err != nil {
			return "", err
		}
		if len(ts) < 2 || !ts[0].sym(",") {
			return "", unknown(ts)
		}
		e, err := p.expression(ts[1:])
		return typ + ", " + e, err
	case fn == "CAST" || fn == "TRY_CAST":
		depth := 0
		for i, t := range ts {
			if t.sym("(") {
				depth++
			} else if t.sym(")") {
				depth--
			} else if depth == 0 && t.is("AS") {
				e, err := p.expression(ts[:i])
				if err != nil {
					return "", err
				}
				rest := ts[i+1:]
				typ, err := p.castType(&rest)
				if err != nil {
					return "", err
				}
				if len(rest) > 0 || typ == "" {
					return "", unknown(rest)
				}
				return e + " AS " + typ, nil
			}
		}
		return "", unknown(ts)
	}
	return p.expression(ts)
}

func (p *parser) expressionAfterUnit(ts []tok) (string, error) {
	if ts[0].sym(",") {
		e, err := p.expression(ts[1:])
		return ", " + e, err
	}
	e, err := p.expression(ts) // EXTRACT(YEAR FROM x)
	return " " + e, err
}

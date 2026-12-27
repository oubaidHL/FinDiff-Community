// SPDX-License-Identifier: AGPL-3.0-only

package dumps

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/dumpfmt"
)

// Anonymisation actions. A column no rule matches is kept as it is.
const (
	ActionKeep  = "keep"  // leave the value (lets an early rule exempt a column from a later broad one)
	ActionNull  = "null"  // replace by NULL
	ActionFixed = "fixed" // replace by one fixed value
	ActionMask  = "mask"  // keep the last N characters, star the rest
	ActionHash  = "hash"  // deterministic replacement of the same shape: equal inputs stay equal
	ActionFake  = "fake"  // deterministic realistic value of a kind (email, name, ...)
)

// Rule says what to do to the columns it matches. Table and Column are comma-separated glob
// patterns ("*" any run of characters), compared case-insensitively. Table is tried against
// "schema.table" and against the bare table name.
type Rule struct {
	Table  string `json:"table"`
	Column string `json:"column"`
	Action string `json:"action"`
	Value  string `json:"value,omitempty"` // fixed
	Keep   int    `json:"keep,omitempty"`  // mask
	Kind   string `json:"kind,omitempty"`  // fake
}

// AnonymizeOptions selects what an export hides. Inline rules win over the template's.
type AnonymizeOptions struct {
	TemplateID string `json:"template_id,omitempty"`
	Rules      []Rule `json:"rules,omitempty"`
}

var fakeKinds = map[string]bool{"name": true, "first_name": true, "last_name": true, "email": true, "phone": true, "iban": true, "company": true, "city": true}

// FakeKinds lists the kinds a fake rule accepts, for the UI.
func FakeKinds() []string {
	return []string{"name", "first_name", "last_name", "email", "phone", "iban", "company", "city"}
}

// ValidateRules rejects a rule that could not work, before any data is read.
func ValidateRules(rules []Rule) error {
	for i, r := range rules {
		at := fmt.Sprintf("rule %d", i+1)
		if strings.TrimSpace(r.Column) == "" {
			return fmt.Errorf("%s: a column pattern is required", at)
		}
		for _, p := range splitPatterns(r.Table + "," + r.Column) {
			if _, err := path.Match(p, ""); err != nil {
				return fmt.Errorf("%s: bad pattern %q", at, p)
			}
		}
		switch r.Action {
		case ActionKeep, ActionNull, ActionHash:
		case ActionFixed:
			if r.Value == "" {
				return fmt.Errorf("%s: a fixed value is required", at)
			}
		case ActionMask:
			if r.Keep < 0 || r.Keep > 32 {
				return fmt.Errorf("%s: characters kept must be between 0 and 32", at)
			}
		case ActionFake:
			if !fakeKinds[r.Kind] {
				return fmt.Errorf("%s: unknown fake kind %q", at, r.Kind)
			}
		default:
			return fmt.Errorf("%s: unknown action %q", at, r.Action)
		}
	}
	return nil
}

func splitPatterns(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.ToLower(strings.TrimSpace(p)); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func matchAny(patterns string, names ...string) bool {
	ps := splitPatterns(patterns)
	if len(ps) == 0 {
		return true // an empty table pattern means every table
	}
	for _, p := range ps {
		for _, n := range names {
			if ok, _ := path.Match(p, strings.ToLower(n)); ok {
				return true
			}
		}
	}
	return false
}

// Anonymizer applies rules with a secret salt that exists only for one export: the same value
// gets the same replacement everywhere in that dump (so joins and foreign keys keep working),
// but nobody can recompute it afterwards to reverse or match against another dump.
type Anonymizer struct {
	rules []Rule
	salt  []byte
}

func NewAnonymizer(rules []Rule, salt []byte) (*Anonymizer, error) {
	if err := ValidateRules(rules); err != nil {
		return nil, err
	}
	return &Anonymizer{rules: rules, salt: salt}, nil
}

// ColumnPlan is what happens to one column.
type ColumnPlan struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	PK     bool   `json:"pk"`
	Action string `json:"action"`
	Rule   int    `json:"rule"` // 1-based index of the matching rule, 0 when none
}

// TableAnon is an Anonymizer bound to one table's columns.
type TableAnon struct {
	Plan []ColumnPlan
	fns  []func(any) any
}

// ForTable resolves the first matching rule per column. A rule that would break a key (null,
// fixed or mask on a primary key column) is refused rather than producing a dump that cannot load.
func (a *Anonymizer) ForTable(table string, cols []dumpfmt.Column) (*TableAnon, error) {
	bare := table
	if i := strings.LastIndex(table, "."); i >= 0 {
		bare = table[i+1:]
	}
	ta := &TableAnon{Plan: make([]ColumnPlan, len(cols)), fns: make([]func(any) any, len(cols))}
	for i, c := range cols {
		ta.Plan[i] = ColumnPlan{Name: c.Name, Type: c.Type, PK: c.PK, Action: ActionKeep}
		for ri, r := range a.rules {
			if !matchAny(r.Table, table, bare) || !matchAny(r.Column, c.Name) {
				continue
			}
			ta.Plan[i].Action, ta.Plan[i].Rule = r.Action, ri+1
			if r.Action == ActionKeep {
				break
			}
			if c.PK && (r.Action == ActionNull || r.Action == ActionFixed || r.Action == ActionMask) {
				return nil, fmt.Errorf("%s.%s is part of the primary key: %q would make rows collide, use hash or fake", table, c.Name, r.Action)
			}
			ta.fns[i] = a.fn(r)
			break
		}
	}
	return ta, nil
}

// Apply rewrites vals in place. NULL stays NULL: absence is not personal data and keeping it
// leaves NOT NULL columns satisfiable.
func (t *TableAnon) Apply(vals []any) {
	for i, f := range t.fns {
		if f != nil && vals[i] != nil {
			vals[i] = f(vals[i])
		}
	}
}

// Active reports whether any column is rewritten.
func (t *TableAnon) Active() bool {
	for _, f := range t.fns {
		if f != nil {
			return true
		}
	}
	return false
}

func (a *Anonymizer) fn(r Rule) func(any) any {
	switch r.Action {
	case ActionNull:
		return func(any) any { return nil }
	case ActionFixed:
		return func(any) any { return r.Value }
	case ActionMask:
		return func(v any) any {
			if s, ok := v.(string); ok {
				return maskString(s, r.Keep)
			}
			return a.hash(v)
		}
	case ActionFake:
		return func(v any) any {
			if s, ok := v.(string); ok {
				return a.fake(s, r.Kind)
			}
			return a.hash(v)
		}
	default:
		return a.hash
	}
}

func maskString(s string, keep int) string {
	rs := []rune(s)
	if keep >= len(rs) {
		keep = 0 // masking everything is safer than leaking a short value whole
	}
	for i := 0; i < len(rs)-keep; i++ {
		rs[i] = '*'
	}
	return string(rs)
}

func (a *Anonymizer) sum(v any) []byte {
	m := hmac.New(sha256.New, a.salt)
	fmt.Fprintf(m, "%T:%v", v, v)
	return m.Sum(nil)
}

var numericText = regexp.MustCompile(`^-?\d+(\.\d+)?$`)

// hash replaces a value by one of the same type and a length that still fits the column.
func (a *Anonymizer) hash(v any) any {
	h := a.sum(v)
	switch x := v.(type) {
	case string:
		if numericText.MatchString(x) {
			return digitsLike(x, h)
		}
		n := utf8.RuneCountInString(x)
		if n > 32 {
			n = 32
		}
		return hex.EncodeToString(h)[:n]
	case []byte:
		out := make([]byte, len(x))
		for i := range out {
			out[i] = h[i%len(h)]
		}
		return out
	case int64:
		return signed(x < 0, a.permute(abs64(x), math.MaxInt32))
	case int:
		return int(signed(x < 0, a.permute(abs64(int64(x)), math.MaxInt32)))
	case int32:
		return int32(signed(x < 0, a.permute(abs64(int64(x)), math.MaxInt32)))
	case int16:
		return int16(signed(x < 0, a.permute(abs64(int64(x)), math.MaxInt16)))
	case float64:
		ax := x
		if ax < 0 {
			ax = -ax
		}
		f := float64(scaleToDigits(binary.BigEndian.Uint64(h), digitCount(uint64(ax))))
		if x < 0 {
			f = -f
		}
		return f
	case common.TextTime:
		moved := a.hash(x.Time).(time.Time)
		if len(x.Text) == len(time.DateOnly) {
			return moved.Format(time.DateOnly)
		}
		return moved.Format("2006-01-02 15:04:05.999999999")
	case time.Time:
		days := int(binary.BigEndian.Uint32(h)%731) - 365
		return x.AddDate(0, 0, days)
	case bool:
		return x // two values carry no identity
	default:
		return nil
	}
}

func abs64(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}

func signed(neg bool, n int64) int64 {
	if neg {
		return -n
	}
	return n
}

func digitCount(n uint64) int {
	d := 1
	for n >= 10 {
		n /= 10
		d++
	}
	return d
}

// scaleToDigits maps h to a number with at most d digits (so it fits the original's column).
func scaleToDigits(h uint64, d int) int64 {
	if d > 18 {
		d = 18
	}
	mod := uint64(1)
	for i := 0; i < d; i++ {
		mod *= 10
	}
	return int64(h % mod)
}

// permute maps n to another non-negative integer with the same number of digits, bijectively:
// two different inputs never collide, so a hashed integer primary key stays a key. The result
// also stays within the width of the original's type (it fits the column the original fit).
func (a *Anonymizer) permute(n, smallMax int64) int64 {
	d := digitCount(uint64(n))
	lo, hi := int64(0), int64(10)
	if d > 1 {
		lo = pow10(d - 1)
		hi = lo * 10
	}
	if d >= 19 {
		return n // beyond 18 digits there is no room to permute within the type; leave it
	}
	if n <= smallMax && hi > smallMax+1 {
		hi = smallMax + 1
	} else if n > smallMax && lo < smallMax+1 {
		lo = smallMax + 1
	}
	m := uint64(hi - lo)
	bits := 1
	for (uint64(1) << (2 * bits)) < m {
		bits++
	}
	mask := (uint64(1) << bits) - 1
	x := uint64(n - lo)
	for {
		l, r := x>>bits, x&mask
		for round := byte(0); round < 4; round++ {
			f := a.round(round, r) & mask
			l, r = r, l^f
		}
		x = l<<bits | r
		if x < m {
			return lo + int64(x)
		}
	}
}

func (a *Anonymizer) round(i byte, v uint64) uint64 {
	m := hmac.New(sha256.New, a.salt)
	var b [9]byte
	b[0] = i
	binary.BigEndian.PutUint64(b[1:], v)
	m.Write(b[:])
	return binary.BigEndian.Uint64(m.Sum(nil))
}

func pow10(n int) int64 {
	p := int64(1)
	for i := 0; i < n; i++ {
		p *= 10
	}
	return p
}

// digitsLike keeps the shape of a numeric string (sign, decimal point, length).
func digitsLike(s string, h []byte) string {
	b := []byte(s)
	k := 0
	for i, c := range b {
		if c >= '0' && c <= '9' {
			b[i] = '0' + h[k%len(h)]%10
			k++
		}
	}
	return string(b)
}

var (
	firstNames = []string{"Alex", "Sam", "Jordan", "Taylor", "Morgan", "Casey", "Robin", "Jamie", "Camille", "Noa", "Eden", "Lou", "Sacha", "Charlie", "Dominique", "Andrea"}
	lastNames  = []string{"Martin", "Bernard", "Dubois", "Thomas", "Robert", "Richard", "Petit", "Durand", "Leroy", "Moreau", "Simon", "Laurent", "Lefebvre", "Michel", "Garcia", "David"}
	companies  = []string{"Acme", "Northwind", "Globex", "Initech", "Umbrella", "Hooli", "Vandelay", "Stark", "Wayne", "Wonka", "Soylent", "Cyberdyne"}
	cities     = []string{"Springfield", "Rivertown", "Lakeside", "Fairview", "Oakdale", "Brookfield", "Hillcrest", "Eastport"}
)

// fake builds a realistic value from the hash alone, so equal inputs give equal outputs and no
// dictionary of real people is ever involved. A result longer than the original falls back to
// the shorter hash form, so it still fits the column.
func (a *Anonymizer) fake(s, kind string) string {
	h := a.sum(s)
	pick := func(l []string, i int) string { return l[int(h[i])%len(l)] }
	tag := hex.EncodeToString(h)[:6]
	var out string
	switch kind {
	case "first_name":
		out = pick(firstNames, 0)
	case "last_name":
		out = pick(lastNames, 1)
	case "name":
		out = pick(firstNames, 0) + " " + pick(lastNames, 1)
	case "company":
		out = pick(companies, 2) + " " + tag
	case "city":
		out = pick(cities, 3)
	case "email":
		out = tag + "@example.com"
	case "phone":
		out = "+1555" + digitsLike("0000000", h[4:])
	case "iban":
		// IBAN lengths differ by country: follow the original's length so the value fits.
		n := utf8.RuneCountInString(s)
		if n < 6 || n > 34 {
			n = 27
		}
		out = "FR76" + digitsLike(strings.Repeat("0", n-4), h[4:])
	}
	if kind == "email" && utf8.RuneCountInString(out) > utf8.RuneCountInString(s) {
		out = tag + "@e.co" // still an address, for narrow columns
	}
	if utf8.RuneCountInString(out) > utf8.RuneCountInString(s) {
		n := utf8.RuneCountInString(s)
		if n > 32 {
			n = 32
		}
		return hex.EncodeToString(h)[:n]
	}
	return out
}

// BuiltinTemplates are ready-made rule sets: they match common column names, so a team starts
// from them instead of an empty page. They are read-only; copy one to adapt it.
func BuiltinTemplates() []BuiltinTemplate {
	return []BuiltinTemplate{{
		ID:          "builtin:personal-data",
		Name:        "Personal data (common column names)",
		Description: "Replaces names, emails, phones, IBANs and addresses by realistic fakes, and passwords and tokens by hashes. Review the column list before sharing: names can differ.",
		Rules: []Rule{
			{Column: "password*,*password,passwd,*secret*,*token*,api_key,*_key_hash,salt", Action: ActionHash},
			{Column: "email,*_email,email_*,e_mail,mail", Action: ActionFake, Kind: "email"},
			{Column: "first_name,firstname,given_name,prenom", Action: ActionFake, Kind: "first_name"},
			{Column: "last_name,lastname,surname,family_name,nom", Action: ActionFake, Kind: "last_name"},
			{Column: "full_name,fullname,name,customer_name,client_name,contact_name", Action: ActionFake, Kind: "name"},
			{Column: "phone*,*_phone,mobile*,tel,telephone,*_tel", Action: ActionFake, Kind: "phone"},
			{Column: "iban,*_iban,bic,swift,card_number,*_card_number", Action: ActionFake, Kind: "iban"},
			{Column: "company,company_name,employer,organisation,organization", Action: ActionFake, Kind: "company"},
			{Column: "city,ville", Action: ActionFake, Kind: "city"},
			{Column: "address*,*_address,street*,zip*,postal*,postcode,adresse", Action: ActionMask, Keep: 0},
			{Column: "birth*,dob,date_of_birth,date_naissance", Action: ActionHash},
			{Column: "ssn,national_id,passport*,tax_id,cin,cnss", Action: ActionHash},
		},
	}}
}

type BuiltinTemplate struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Rules       []Rule `json:"rules"`
}

func builtinRules(id string) ([]Rule, string, bool) {
	for _, b := range BuiltinTemplates() {
		if b.ID == id {
			return b.Rules, b.Name, true
		}
	}
	return nil, "", false
}

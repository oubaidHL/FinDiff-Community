// SPDX-License-Identifier: AGPL-3.0-only

// Package quality evaluates user-defined data-quality rules against a
// monitored database. Everything it runs is a read-only COUNT through the
// adapters; table and column names are checked against the live schema first.
package quality

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters"
	"github.com/networkini/findiff/backend/internal/adapters/registry"
	"github.com/networkini/findiff/backend/internal/crypto"
	"github.com/networkini/findiff/backend/internal/notify"
	"github.com/networkini/findiff/backend/internal/store"
	"github.com/networkini/findiff/backend/internal/telemetry"
)

const (
	KindUnique  = "unique"
	KindNotNull = "not_null"
	KindRange   = "range"

	StatusPass  = "PASS"
	StatusFail  = "FAIL"
	StatusError = "ERROR"
)

type Service struct {
	store *store.Store
	box   *crypto.Box
}

func New(s *store.Store, box *crypto.Box) *Service { return &Service{store: s, box: box} }

func (s *Service) open(ctx context.Context, databaseID string) (adapters.DBAdapter, error) {
	db, err := s.store.GetMonitoredDatabase(ctx, databaseID)
	if err != nil {
		return nil, err
	}
	if db == nil {
		return nil, errors.New("database not found")
	}
	conn, err := s.box.DecryptConnection(db.ConnectionStringEncrypted)
	if err != nil {
		return nil, fmt.Errorf("reading connection string: %w", err)
	}
	return registry.Open(ctx, db.EngineType, conn)
}

func isNumericType(t string) bool {
	t = strings.ToLower(t)
	for _, k := range []string{"int", "numeric", "decimal", "float", "double", "real", "number", "money", "serial"} {
		if strings.Contains(t, k) {
			return true
		}
	}
	return false
}

// ValidateRule checks a rule against the live schema and returns the table's
// canonical name. It is the gate that keeps request text out of SQL: only names
// found in the schema are ever quoted into a statement.
func ValidateRule(r store.QualityRule, schema []adapters.TableMetadata) (string, []string, error) {
	switch r.Kind {
	case KindUnique, KindNotNull, KindRange:
	default:
		return "", nil, errors.New("kind must be unique, not_null or range")
	}
	table, ok := adapters.Readable(schema)[r.Table]
	if !ok {
		return "", nil, fmt.Errorf("table %q does not exist in this database", r.Table)
	}
	if len(r.Columns) == 0 {
		return "", nil, errors.New("choose at least one column")
	}
	if r.Kind != KindUnique && len(r.Columns) != 1 {
		return "", nil, errors.New("this rule applies to exactly one column")
	}
	if len(r.Columns) > 8 {
		return "", nil, errors.New("a unique key can have at most 8 columns")
	}
	byLower := map[string]adapters.ColumnMetadata{}
	for _, c := range table.Columns {
		byLower[strings.ToLower(c.ColumnName)] = c
	}
	canon := make([]string, 0, len(r.Columns))
	seen := map[string]bool{}
	for _, c := range r.Columns {
		col, ok := byLower[strings.ToLower(c)]
		if !ok {
			return "", nil, fmt.Errorf("column %q does not exist in %s", c, r.Table)
		}
		if seen[col.ColumnName] {
			return "", nil, fmt.Errorf("column %q is listed twice", c)
		}
		seen[col.ColumnName] = true
		canon = append(canon, col.ColumnName)
	}
	if r.Kind == KindRange {
		if r.Min == nil && r.Max == nil {
			return "", nil, errors.New("give a minimum, a maximum or both")
		}
		for _, v := range []*float64{r.Min, r.Max} {
			if v != nil && (math.IsNaN(*v) || math.IsInf(*v, 0)) {
				return "", nil, errors.New("range bounds must be finite numbers")
			}
		}
		if r.Min != nil && r.Max != nil && *r.Min > *r.Max {
			return "", nil, errors.New("the minimum is greater than the maximum")
		}
		if !isNumericType(byLower[strings.ToLower(canon[0])].DataType) {
			return "", nil, fmt.Errorf("column %q is not numeric (type %s); ranges apply to numbers", canon[0], byLower[strings.ToLower(canon[0])].DataType)
		}
	}
	return table.QualifiedName(), canon, nil
}

// CreateRule validates against the live schema and stores the rule with canonical names.
func (s *Service) CreateRule(ctx context.Context, r store.QualityRule) (string, error) {
	a, err := s.open(ctx, r.DatabaseID)
	if err != nil {
		return "", err
	}
	defer a.Close()
	schema, err := a.GetMetadata(ctx)
	if err != nil {
		return "", fmt.Errorf("reading schema: %w", err)
	}
	table, cols, err := ValidateRule(r, schema)
	if err != nil {
		return "", err
	}
	r.Table, r.Columns = table, cols
	if strings.TrimSpace(r.Name) == "" {
		r.Name = defaultName(r)
	}
	r.Enabled = true
	return s.store.CreateQualityRule(ctx, r)
}

func defaultName(r store.QualityRule) string {
	switch r.Kind {
	case KindUnique:
		return fmt.Sprintf("%s: unique (%s)", r.Table, strings.Join(r.Columns, ", "))
	case KindNotNull:
		return fmt.Sprintf("%s.%s: not null", r.Table, r.Columns[0])
	default:
		return fmt.Sprintf("%s.%s: in range", r.Table, r.Columns[0])
	}
}

// Evaluate runs one rule. A count above zero is a FAIL; a rule that cannot run
// (table dropped, permissions) is an ERROR, never a PASS.
func Evaluate(ctx context.Context, qc adapters.QualityChecker, r store.QualityRule) (string, int64, error) {
	var n int64
	var err error
	switch r.Kind {
	case KindUnique:
		n, err = qc.CountDuplicateKeys(ctx, r.Table, r.Columns)
	case KindNotNull:
		n, err = qc.CountNulls(ctx, r.Table, r.Columns[0])
	case KindRange:
		n, err = qc.CountOutOfRange(ctx, r.Table, r.Columns[0], r.Min, r.Max)
	default:
		err = fmt.Errorf("unknown rule kind %q", r.Kind)
	}
	if err != nil {
		return StatusError, 0, err
	}
	if n > 0 {
		return StatusFail, n, nil
	}
	return StatusPass, 0, nil
}

// RunAll evaluates every enabled rule of a database and stores the outcomes.
func (s *Service) RunAll(ctx context.Context, databaseID string) ([]store.QualityRule, error) {
	rules, err := s.store.ListQualityRules(ctx, databaseID)
	if err != nil {
		return nil, err
	}
	a, err := s.open(ctx, databaseID)
	if err != nil {
		return nil, err
	}
	defer a.Close()
	qc, ok := a.(adapters.QualityChecker)
	if !ok {
		return nil, errors.New("this engine does not support data-quality checks")
	}
	schema, err := a.GetMetadata(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading schema: %w", err)
	}
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Checked again: the connection may point at another database by now.
		status, n := StatusError, int64(0)
		_, _, evalErr := ValidateRule(r, schema)
		if evalErr == nil {
			status, n, evalErr = Evaluate(ctx, qc, r)
		}
		msg := ""
		if evalErr != nil {
			msg = evalErr.Error()
		}
		_ = s.store.RecordQualityResult(ctx, r.ID, status, n, msg)
	}
	return s.store.ListQualityRules(ctx, databaseID)
}

// recheckAfter is a little under a day so the hourly look keeps the check near the same hour.
const recheckAfter = 23*time.Hour + 30*time.Minute

func due(rules []store.QualityRule, now time.Time) bool {
	for _, r := range rules {
		if r.Enabled && (r.LastRunAt == nil || now.Sub(*r.LastRunAt) >= recheckAfter) {
			return true
		}
	}
	return false
}

// newProblems lists the rules that went wrong in this run and were not already wrong before, so
// a rule that stays broken is announced once and not every day.
func newProblems(before, after []store.QualityRule) []string {
	old := map[string]string{}
	for _, r := range before {
		old[r.ID] = r.LastStatus
	}
	var out []string
	for _, r := range after {
		if !r.Enabled || r.LastStatus == old[r.ID] {
			continue
		}
		switch r.LastStatus {
		case StatusFail:
			out = append(out, fmt.Sprintf("• %s: %d problem(s) found", r.Name, r.LastCount))
		case StatusError:
			out = append(out, fmt.Sprintf("• %s: could not be checked (%s)", r.Name, r.LastError))
		}
	}
	return out
}

// RunDue checks the rules of every active database once a day and alerts when a rule starts to fail.
func (s *Service) RunDue(ctx context.Context, now time.Time, rec *telemetry.Recorder, send func(context.Context, notify.Notice)) {
	dbs, err := s.store.ListMonitoredDatabases(ctx)
	if err != nil {
		return
	}
	for _, db := range dbs {
		before, err := s.store.ListQualityRules(ctx, db.ID)
		if err != nil || !db.IsActive || !due(before, now) {
			continue
		}
		id := db.ID
		dbCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		after, err := s.RunAll(dbCtx, db.ID)
		cancel()
		if err != nil {
			rec.Emit(ctx, "QUALITY_CHECK_FAILED", "quality", telemetry.Error, &id, "daily data-quality check failed: "+err.Error(), nil)
			continue
		}
		problems := newProblems(before, after)
		if len(problems) == 0 {
			continue
		}
		text := strings.Join(problems, "\n")
		rec.Emit(ctx, "QUALITY_RULE_FAILED", "quality", telemetry.Warn, &id, text, nil)
		send(ctx, notify.Notice{DatabaseID: db.ID, Kind: "QUALITY_RULE_FAILED", Title: "Data-quality rules failed", Text: text})
	}
}

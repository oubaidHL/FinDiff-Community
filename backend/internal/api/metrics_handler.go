// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5/middleware"
)

// httpCounter counts responses by status class for findiff_http_requests_total.
// In-process only: it resets on restart, which is the normal counter contract
// Prometheus expects (rate() handles resets).
type httpCounter struct {
	mu     sync.Mutex
	counts map[string]uint64
}

func newHTTPCounter() *httpCounter { return &httpCounter{counts: map[string]uint64{}} }

func (c *httpCounter) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)
		status := ww.Status()
		if status == 0 {
			status = http.StatusOK
		}
		class := fmt.Sprintf("%dxx", status/100)
		c.mu.Lock()
		c.counts[class]++
		c.mu.Unlock()
	})
}

func (c *httpCounter) snapshot() map[string]uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]uint64, len(c.counts))
	for k, v := range c.counts {
		out[k] = v
	}
	return out
}

// SetMetricsToken enables GET /api/metrics, protected by this bearer token.
// With no token the endpoint stays disabled (404): Prometheus can't use the
// session cookie, and an unauthenticated endpoint would leak database names
// and activity levels.
func (s *Server) SetMetricsToken(token string) { s.metricsToken = token }

// handleLive is the liveness probe: the process is up and serving.
func (s *Server) handleLive(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleReady is the readiness probe: the local store answers queries.
func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.store.DB().PingContext(ctx); err != nil {
		writeError(w, http.StatusServiceUnavailable, "store not ready")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if s.metricsToken == "" {
		http.NotFound(w, r)
		return
	}
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if subtle.ConstantTimeCompare([]byte(got), []byte(s.metricsToken)) != 1 {
		w.Header().Set("WWW-Authenticate", `Bearer realm="findiff-metrics"`)
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	var b strings.Builder
	writeMetric(&b, "findiff_up", "gauge", "1 when the FinDiff process is serving.", nil, 1)

	db := s.store.DB()
	// Every timestamp column is written in UTC (Go's time.Now().UTC() or
	// SQLite's CURRENT_TIMESTAMP), and they are compared as strings, so the
	// cutoffs must be UTC too or the window silently shifts by the local offset.
	since24h := time.Now().UTC().Add(-24 * time.Hour)
	since1h := time.Now().UTC().Add(-time.Hour)

	// Each block degrades independently: one failing query must not blank the
	// whole scrape, and findiff_scrape_errors tells the operator it happened.
	scrapeErrors := 0

	if rows, err := db.QueryContext(ctx, `SELECT COALESCE(is_active,1), COUNT(*) FROM monitored_databases GROUP BY COALESCE(is_active,1)`); err == nil {
		series := map[string]float64{"active": 0, "inactive": 0}
		for rows.Next() {
			var active int
			var n float64
			if rows.Scan(&active, &n) == nil {
				if active == 1 {
					series["active"] = n
				} else {
					series["inactive"] = n
				}
			}
		}
		rows.Close()
		writeLabeled(&b, "findiff_monitored_databases", "gauge", "Monitored databases by state.", "state", series)
	} else {
		scrapeErrors++
	}

	if series, err := countBy(ctx, db, `SELECT change_type, COUNT(*) FROM diff_events WHERE detected_at >= ? GROUP BY change_type`, since24h); err == nil {
		fillZero(series, "INSERT", "UPDATE", "DELETE")
		writeLabeled(&b, "findiff_diff_events_24h", "gauge", "Diff events detected in the last 24 hours, by change type.", "change_type", series)
	} else {
		scrapeErrors++
	}

	var unexpected float64
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM diff_events WHERE detected_at >= ? AND expected = 0`, since24h).Scan(&unexpected); err == nil {
		writeMetric(&b, "findiff_diff_events_unexpected_24h", "gauge", "Diff events in the last 24 hours not covered by an expected change.", nil, unexpected)
	} else {
		scrapeErrors++
	}

	var runsOK, runsErr, avgMs, rowsScanned float64
	if err := db.QueryRowContext(ctx, `
		SELECT
			COALESCE(SUM(CASE WHEN error_message IS NULL OR error_message = '' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN error_message IS NOT NULL AND error_message <> '' THEN 1 ELSE 0 END), 0),
			COALESCE(AVG(duration_ms), 0),
			COALESCE(SUM(rows_scanned), 0)
		FROM scan_runs WHERE finished_at >= ?`, since24h).Scan(&runsOK, &runsErr, &avgMs, &rowsScanned); err == nil {
		writeLabeled(&b, "findiff_scan_runs_24h", "gauge", "Per-table scan runs in the last 24 hours, by result.", "result", map[string]float64{"ok": runsOK, "error": runsErr})
		writeMetric(&b, "findiff_scan_duration_avg_seconds_24h", "gauge", "Average per-table scan duration over the last 24 hours.", nil, avgMs/1000)
		writeMetric(&b, "findiff_scan_rows_scanned_24h", "gauge", "Rows read from monitored databases in the last 24 hours.", nil, rowsScanned)
	} else {
		scrapeErrors++
	}

	var lastScan sql.NullTime
	if err := db.QueryRowContext(ctx, `SELECT finished_at FROM scan_runs ORDER BY finished_at DESC LIMIT 1`).Scan(&lastScan); err == nil || err == sql.ErrNoRows {
		var ts float64
		if lastScan.Valid {
			ts = float64(lastScan.Time.Unix())
		}
		writeMetric(&b, "findiff_last_scan_timestamp_seconds", "gauge", "Unix time of the most recent finished scan (0 if none). Alert on time() minus this.", nil, ts)
	} else {
		scrapeErrors++
	}

	if series, err := countBy(ctx, db, `SELECT severity, COUNT(*) FROM app_events WHERE created_at >= ? GROUP BY severity`, since1h); err == nil {
		fillZero(series, "INFO", "WARN", "ERROR")
		writeLabeled(&b, "findiff_app_events_1h", "gauge", "System Health events in the last hour, by severity.", "severity", series)
	} else {
		scrapeErrors++
	}

	httpSeries := map[string]float64{}
	for class, n := range s.httpCount.snapshot() {
		httpSeries[class] = float64(n)
	}
	writeLabeled(&b, "findiff_http_requests_total", "counter", "HTTP responses served since process start, by status class.", "code", httpSeries)
	writeMetric(&b, "findiff_scrape_errors", "gauge", "Metric queries that failed during this scrape.", nil, float64(scrapeErrors))

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = w.Write([]byte(b.String()))
}

func countBy(ctx context.Context, db *sql.DB, query string, since time.Time) (map[string]float64, error) {
	rows, err := db.QueryContext(ctx, query, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]float64{}
	for rows.Next() {
		var k sql.NullString
		var n float64
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		out[k.String] = n
	}
	return out, rows.Err()
}

// fillZero makes sure every expected label value is present so a series
// doesn't disappear (and alerts on absence don't misfire) when its count is 0.
func fillZero(m map[string]float64, keys ...string) {
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			m[k] = 0
		}
	}
}

func writeMetric(b *strings.Builder, name, typ, help string, _ map[string]string, v float64) {
	fmt.Fprintf(b, "# HELP %s %s\n# TYPE %s %s\n%s %g\n", name, help, name, typ, name, v)
}

func writeLabeled(b *strings.Builder, name, typ, help, label string, series map[string]float64) {
	fmt.Fprintf(b, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, typ)
	keys := make([]string, 0, len(series))
	for k := range series {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(b, "%s{%s=%q} %g\n", name, label, k, series[k])
	}
}

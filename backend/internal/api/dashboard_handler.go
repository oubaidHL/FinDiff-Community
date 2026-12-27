// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/networkini/findiff/backend/internal/auth"
	"github.com/networkini/findiff/backend/internal/dumps"
	"github.com/networkini/findiff/backend/internal/store"
)

// dashAttention is one thing that needs a person. The UI words it from Kind and the numbers.
type dashAttention struct {
	Kind         string `json:"kind"`
	Severity     string `json:"severity"` // error, warning, info
	DatabaseID   string `json:"database_id,omitempty"`
	DatabaseName string `json:"database_name,omitempty"`
	Count        int    `json:"count"`
	Minutes      int    `json:"minutes,omitempty"`
	Detail       string `json:"detail,omitempty"`
	Href         string `json:"href"`
}

type dashLastExport struct {
	DatabaseID   string     `json:"database_id"`
	DatabaseName string     `json:"database_name"`
	JobID        string     `json:"job_id"`
	Status       string     `json:"status"`
	At           *time.Time `json:"at"`
	Bytes        int64      `json:"bytes"`
	Anonymized   bool       `json:"anonymized"`
}

type dashDumps struct {
	Running          int              `json:"running"`
	Succeeded7d      int              `json:"succeeded_7d"`
	Failed7d         int              `json:"failed_7d"`
	StoredBytes      int64            `json:"stored_bytes"`
	LastExports      []dashLastExport `json:"last_exports"`
	Schedules        int              `json:"schedules"`
	SchedulesFailing int              `json:"schedules_failing"`
	Destinations     int              `json:"destinations"`
	DestinationsDown int              `json:"destinations_failing"`
	PendingRequests  int              `json:"pending_requests"`
}

type dashboardResponse struct {
	*store.Dashboard
	Attention []dashAttention `json:"attention"`
	Dumps     *dashDumps      `json:"dumps"` // administrators only: dumps hold customer data
	Now       time.Time       `json:"now"`
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	now := time.Now().UTC()
	d, err := s.store.DashboardData(r.Context(), days, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	resp := dashboardResponse{Dashboard: d, Attention: []dashAttention{}, Now: now}
	resp.Attention = append(resp.Attention, databaseAttention(d.Databases, now)...)

	if u, ok := currentUser(r); ok && auth.RoleAtLeast(u.Role, auth.RoleAdmin) && s.dumps != nil {
		dd, att := s.dumpsOverview(r, d.Databases, now)
		resp.Dumps = dd
		resp.Attention = append(resp.Attention, att...)
	}
	rank := map[string]int{"error": 0, "warning": 1, "info": 2}
	sort.SliceStable(resp.Attention, func(i, j int) bool { return rank[resp.Attention[i].Severity] < rank[resp.Attention[j].Severity] })
	writeJSON(w, http.StatusOK, resp)
}

// databaseAttention flags databases that stopped being scanned, fail their scans or show anomalies.
func databaseAttention(dbs []store.DashDatabase, now time.Time) []dashAttention {
	out := []dashAttention{}
	for _, d := range dbs {
		if !d.Active {
			continue // paused on purpose
		}
		interval := time.Duration(d.IntervalSeconds) * time.Second
		grace := 3 * interval
		if grace < 10*time.Minute {
			grace = 10 * time.Minute
		}
		switch {
		case d.LastScanAt == nil && now.Sub(d.CreatedAt) > grace:
			out = append(out, dashAttention{Kind: "never_scanned", Severity: "warning", DatabaseID: d.ID, DatabaseName: d.Name, Href: "/databases"})
		case d.LastScanAt != nil && now.Sub(*d.LastScanAt) > grace:
			out = append(out, dashAttention{Kind: "stale", Severity: "warning", DatabaseID: d.ID, DatabaseName: d.Name, Minutes: int(now.Sub(*d.LastScanAt).Minutes()), Href: "/databases"})
		}
		if d.ScanErrors24h > 0 {
			out = append(out, dashAttention{Kind: "scan_errors", Severity: "error", DatabaseID: d.ID, DatabaseName: d.Name, Count: d.ScanErrors24h, Detail: d.LastScanError, Href: "/system-health"})
		}
		if d.Anomalies7d > 0 {
			out = append(out, dashAttention{Kind: "anomalies", Severity: "info", DatabaseID: d.ID, DatabaseName: d.Name, Count: d.Anomalies7d, Href: "/diff-timeline"})
		}
	}
	return out
}

func (s *Server) dumpsOverview(r *http.Request, dbs []store.DashDatabase, now time.Time) (*dashDumps, []dashAttention) {
	ctx := r.Context()
	out := &dashDumps{LastExports: []dashLastExport{}}
	att := []dashAttention{}
	names := map[string]string{}
	for _, d := range dbs {
		names[d.ID] = d.Name
	}
	week := now.AddDate(0, 0, -7)

	jobs, _ := s.store.ListDumpJobs(ctx, "", "", "", 500) // newest first
	seen := map[string]bool{}
	failedDetail := ""
	for _, j := range jobs {
		switch j.Status {
		case store.DumpQueued, store.DumpRunning:
			out.Running++
		case store.DumpSucceeded:
			if j.CreatedAt.After(week) {
				out.Succeeded7d++
			}
		case store.DumpFailed:
			if j.CreatedAt.After(week) {
				out.Failed7d++
				if failedDetail == "" {
					failedDetail = j.Error
				}
			}
		}
		if j.Status == store.DumpSucceeded && j.FileName != "" {
			out.StoredBytes += j.FileBytes
		}
		if j.Kind == store.DumpKindExport && !seen[j.DatabaseID] && j.Status != store.DumpQueued {
			seen[j.DatabaseID] = true
			out.LastExports = append(out.LastExports, dashLastExport{
				DatabaseID: j.DatabaseID, DatabaseName: names[j.DatabaseID], JobID: j.ID, Status: j.Status,
				At: j.FinishedAt, Bytes: j.FileBytes, Anonymized: dumps.IsAnonymized(j.OptionsJSON),
			})
		}
	}
	for i := range out.LastExports {
		if out.LastExports[i].DatabaseName == "" {
			out.LastExports[i].DatabaseName = "—"
		}
	}
	if out.Failed7d > 0 {
		att = append(att, dashAttention{Kind: "dump_failed", Severity: "error", Count: out.Failed7d, Detail: failedDetail, Href: "/dumps"})
	}

	if scheds, err := s.store.ListDumpSchedules(ctx); err == nil {
		out.Schedules = len(scheds)
		for _, sc := range scheds {
			if sc.Enabled && strings.HasPrefix(sc.LastStatus, "ERROR") {
				out.SchedulesFailing++
				att = append(att, dashAttention{Kind: "schedule_failed", Severity: "error", Detail: sc.Name + ": " + strings.TrimSpace(strings.TrimPrefix(sc.LastStatus, "ERROR:")), Href: "/dumps"})
			}
		}
	}
	if ds, err := s.store.ListDumpDestinations(ctx); err == nil {
		out.Destinations = len(ds)
		for _, d := range ds {
			if d.LastStatus == "error" {
				out.DestinationsDown++
				att = append(att, dashAttention{Kind: "destination_failed", Severity: "error", Detail: d.Name + ": " + d.LastError, Href: "/dumps"})
			}
		}
	}
	if reqs, err := s.store.ListShareRequests(ctx, "pending", ""); err == nil && len(reqs) > 0 {
		out.PendingRequests = len(reqs)
		att = append(att, dashAttention{Kind: "share_requests", Severity: "warning", Count: len(reqs), Href: "/share-requests"})
	}
	return out, att
}

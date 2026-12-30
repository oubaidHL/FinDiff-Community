// SPDX-License-Identifier: AGPL-3.0-only

package adapters

import (
	"context"
	"time"
)

// StatisticsReader is implemented by every engine. It reads what the database itself knows about its
// optimizer statistics: how old they are and how their gathering went. It never gathers, locks,
// deletes or flushes anything.
type StatisticsReader interface {
	ReadStatistics(ctx context.Context, want StatisticsRequest) (*StatisticsReport, error)
}

type StatisticsRequest struct {
	RunsSince time.Time // gather runs that started earlier are left out
	// Jobs are extra names of scheduler jobs (OWNER.NAME, * for anything) that gather statistics
	// although nothing in the database says so.
	Jobs []string
	// Watched are the tables, as TableMetadata.QualifiedName, that are read however many there are.
	Watched []string
}

// Kinds of StatisticsObject.
const (
	StatsTable        = "table"
	StatsPartition    = "partition"
	StatsSubpartition = "subpartition"
	StatsIndex        = "index"
	StatsColumns      = "columns" // SQL Server statistics that belong to no index
)

// StatisticsObject is the state of the statistics of one table, or of one part of it.
type StatisticsObject struct {
	Table string `json:"table"`          // as TableMetadata.QualifiedName
	Kind  string `json:"kind"`           // see above
	Name  string `json:"name,omitempty"` // of the part; empty for the table itself

	LastAnalyzed *time.Time `json:"last_analyzed"`    // nil: never, or not known
	NumRows      *int64     `json:"num_rows"`         // as the statistics say
	Changes      *int64     `json:"changes"`          // rows changed since the last gathering; nil: not known
	StaleAfter   *int64     `json:"stale_after"`      // number of changes that makes them stale, where the engine tells
	Unchanged    bool       `json:"unchanged"`        // no change is known since the last gathering; also when changes cannot be known
	Stale        bool       `json:"stale"`            // too many rows changed since
	Missing      bool       `json:"missing"`          // never gathered, although there may be rows
	Locked       string     `json:"locked,omitempty"` // what is locked: ALL, DATA, CACHE
	AutoOff      bool       `json:"auto_off"`         // the database does not renew them by itself
	Incremental  bool       `json:"incremental"`      // global statistics are derived from the partitions
}

// Results of a StatisticsRun.
const (
	RunCompleted = "completed"
	RunRunning   = "running"
	RunFailed    = "failed"
	RunTimedOut  = "timed_out"
	RunStopped   = "stopped"
	RunOther     = "other"
)

// Sources of a StatisticsRun.
const (
	RunFromGather = "gather"    // a call of the gathering procedure, by whoever
	RunFromTask   = "task"      // one object within such a call
	RunFromAuto   = "auto"      // the automatic job of the database
	RunFromJob    = "scheduler" // a job that somebody scheduled
)

// StatisticsRun is one attempt to gather statistics.
type StatisticsRun struct {
	ID        string     `json:"id"`
	Source    string     `json:"source"`
	Name      string     `json:"name"`             // operation or job
	Target    string     `json:"target,omitempty"` // table, schema or partition
	Job       string     `json:"job,omitempty"`    // the job that made the call
	Status    string     `json:"status"`
	RawStatus string     `json:"raw_status"` // in the words of the database
	Start     time.Time  `json:"start"`
	End       *time.Time `json:"end"`
	Seconds   float64    `json:"seconds"` // so far, when it is still running
	Error     string     `json:"error,omitempty"`
}

// StatisticsGap is something that could not be read, or only in part.
type StatisticsGap struct {
	Part    string   `json:"part"`             // tables, partitions, indexes, changes, preferences, runs, tasks, auto_job, jobs, truncated_...
	Views   []string `json:"views,omitempty"`  // what the login may not read
	Grants  []string `json:"grants,omitempty"` // what a DBA can run to allow it
	Partial bool     `json:"partial"`          // read from a source that shows less
	Error   string   `json:"error,omitempty"`  // a failure that is not about permissions
}

// StatisticsSetting is a setting of the database that decides how statistics are kept.
type StatisticsSetting struct {
	Name    string `json:"name"`
	Value   string `json:"value"`
	Problem bool   `json:"problem"` // statistics are not renewed because of it
}

type StatisticsReport struct {
	Objects  []StatisticsObject  `json:"objects"`
	Runs     []StatisticsRun     `json:"runs"`
	Gaps     []StatisticsGap     `json:"gaps"`
	Settings []StatisticsSetting `json:"settings"`
	// RunsKnown says that the list of runs is complete enough to conclude that none took place.
	RunsKnown bool `json:"runs_known"`
}

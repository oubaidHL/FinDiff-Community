// SPDX-License-Identifier: AGPL-3.0-only

package notify

import (
	"fmt"
	"strings"
)

// EventStatistics is a problem with the optimizer statistics of a database (see internal/statswatch).
// Its changes are what was seen and what was expected. It never opens an incident.
const EventStatistics = "FINDIFF_STATISTICS"

var statisticsTitles = map[string]string{
	"STATS_OLD":           "old statistics",
	"STATS_STALE":         "stale statistics",
	"STATS_MISSING":       "missing statistics",
	"STATS_LOCKED":        "locked statistics",
	"STATS_AUTO_OFF":      "statistics are not renewed automatically",
	"STATS_GATHER_FAILED": "gathering statistics failed",
	"STATS_GATHER_SLOW":   "gathering statistics takes too long",
	"STATS_NO_RECENT_RUN": "no recent run that gathers statistics",
}

func statisticsTitle(kind string) string {
	if t, ok := statisticsTitles[kind]; ok {
		return t
	}
	return kind
}

func allStatistics(payloads []Payload) bool {
	for _, p := range payloads {
		if p.Event != EventStatistics {
			return false
		}
	}
	return len(payloads) > 0
}

func formatStatistics(p Payload) string {
	var b strings.Builder
	fmt.Fprintf(&b, "*%s* — %s (%s)\n", labelOrRaw(p), statisticsTitle(p.ChangeType), p.Environment)
	for _, c := range p.Changes {
		fmt.Fprintf(&b, "%s: %s\n", c.ColumnLabel, c.NewValue)
	}
	return b.String()
}

func formatStatisticsBatch(payloads []Payload) string {
	var b strings.Builder
	fmt.Fprintf(&b, "*%d problems* with optimizer statistics\n", len(payloads))
	shown := min(len(payloads), maxDetailedEvents)
	for _, p := range payloads[:shown] {
		b.WriteString("\n" + formatStatistics(p))
	}
	if rest := len(payloads) - shown; rest > 0 {
		fmt.Fprintf(&b, "\n…and %d more — see Statistics in FinDiff for the full list.\n", rest)
	}
	return b.String()
}

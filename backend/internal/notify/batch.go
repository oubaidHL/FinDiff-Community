// SPDX-License-Identifier: AGPL-3.0-only

package notify

import (
	"fmt"
	"sort"
	"strings"
)

// maxDetailedEvents bounds how many individual events a batched message spells
// out; the rest are summarised by counts so a 5,000-row change produces a
// readable message, not a wall of text (and not a rejected oversized payload).
const maxDetailedEvents = 10

type tableCount struct {
	label  string
	raw    string
	byType map[string]int
	total  int
}

// summarizeByTable counts events per table (first-seen order) and change type.
func summarizeByTable(payloads []Payload) []tableCount {
	idx := map[string]int{}
	var out []tableCount
	for _, p := range payloads {
		i, ok := idx[p.TableRaw]
		if !ok {
			i = len(out)
			idx[p.TableRaw] = i
			label := p.TableLabel
			if label == "" {
				label = p.TableRaw
			}
			out = append(out, tableCount{label: label, raw: p.TableRaw, byType: map[string]int{}})
		}
		out[i].byType[p.ChangeType]++
		out[i].total++
	}
	return out
}

func describeCounts(byType map[string]int) string {
	types := make([]string, 0, len(byType))
	for t := range byType {
		types = append(types, t)
	}
	sort.Strings(types)
	parts := make([]string, len(types))
	for i, t := range types {
		parts[i] = fmt.Sprintf("%d %s", byType[t], t)
	}
	return strings.Join(parts, ", ")
}

// formatBatch renders one or more payloads as the plain-text body shared by
// Slack, Teams and SMTP. A single payload keeps the exact pre-batching format.
func formatBatch(payloads []Payload) string {
	if len(payloads) == 0 {
		return ""
	}
	if len(payloads) == 1 {
		return formatSummary(payloads[0])
	}
	if allDailySummaries(payloads) { // several databases' summaries in one digest message
		parts := make([]string, len(payloads))
		for i, p := range payloads {
			parts[i] = formatSummary(p)
		}
		return strings.Join(parts, "\n")
	}

	if allStatistics(payloads) {
		return formatStatisticsBatch(payloads)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "*%d changes* detected (%s)\n", len(payloads), payloads[0].Environment)
	for _, tc := range summarizeByTable(payloads) {
		fmt.Fprintf(&b, "• %s (`%s`): %s\n", tc.label, tc.raw, describeCounts(tc.byType))
	}

	shown := len(payloads)
	if shown > maxDetailedEvents {
		shown = maxDetailedEvents
	}
	b.WriteString("\nExamples:\n")
	for _, p := range payloads[:shown] {
		b.WriteString(formatCompact(p))
		b.WriteString("\n")
	}
	if rest := len(payloads) - shown; rest > 0 {
		fmt.Fprintf(&b, "…and %d more — see the Diff Timeline in FinDiff for the full list.\n", rest)
	}
	return b.String()
}

// batchTitle is a one-line headline for subjects and card titles.
func allDailySummaries(payloads []Payload) bool {
	for _, p := range payloads {
		if p.Event != EventDailySummary {
			return false
		}
	}
	return len(payloads) > 0
}

func batchTitle(payloads []Payload) string {
	if allDailySummaries(payloads) {
		if len(payloads) == 1 {
			return "Daily summary — " + payloads[0].TableLabel
		}
		return fmt.Sprintf("Daily summary — %d databases", len(payloads))
	}
	if len(payloads) == 1 {
		p := payloads[0]
		if p.Event == EventNotice {
			return p.noticeTitle()
		}
		if p.Event == EventStatistics {
			return fmt.Sprintf("%s — %s", labelOrRaw(p), statisticsTitle(p.ChangeType))
		}
		return fmt.Sprintf("%s — %s", labelOrRaw(p), p.ChangeType)
	}
	if allStatistics(payloads) {
		return fmt.Sprintf("%d problems with optimizer statistics", len(payloads))
	}
	tables := summarizeByTable(payloads)
	if len(tables) == 1 {
		return fmt.Sprintf("%s — %d changes", tables[0].label, len(payloads))
	}
	return fmt.Sprintf("%d changes across %d tables", len(payloads), len(tables))
}

func labelOrRaw(p Payload) string {
	if p.TableLabel != "" {
		return p.TableLabel
	}
	return p.TableRaw
}

// dedupKey identifies "the same problem" for incident tools: one open
// incident per environment+table, so repeated scans update it instead of
// paging again. A batch spanning several tables (a digest) is keyed per day.
func dedupKey(payloads []Payload) string {
	tables := summarizeByTable(payloads)
	if len(tables) == 1 {
		return fmt.Sprintf("findiff:%s:%s", payloads[0].Environment, tables[0].raw)
	}
	return fmt.Sprintf("findiff:%s:multi:%s", payloads[0].Environment, payloads[0].Timestamp.UTC().Format("2006-01-02"))
}

// formatCompact renders one event on a single line for batched messages, where
// the table and environment are already stated in the header.
func formatCompact(p Payload) string {
	parts := make([]string, 0, len(p.Changes))
	for _, c := range p.Changes {
		switch {
		case c.OldValue != "" && c.NewValue != "":
			parts = append(parts, fmt.Sprintf("%s `%s` → `%s`", c.ColumnLabel, c.OldValue, c.NewValue))
		case c.NewValue != "":
			parts = append(parts, fmt.Sprintf("%s `%s`", c.ColumnLabel, c.NewValue))
		default:
			parts = append(parts, fmt.Sprintf("%s (was `%s`)", c.ColumnLabel, c.OldValue))
		}
	}
	line := strings.Join(parts, "; ")
	if len([]rune(line)) > 200 {
		line = string([]rune(line)[:199]) + "…"
	}
	return fmt.Sprintf("• %s %s: %s", labelOrRaw(p), p.ChangeType, line)
}

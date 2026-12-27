// SPDX-License-Identifier: AGPL-3.0-only

package notify

import (
	"context"
	"fmt"
	"time"
)

// EventNotice is a plain message about something that is not a row change, such as an expected
// change that never came or a data-quality rule that now fails. It follows the alert rules like
// any other event but never opens an incident.
const EventNotice = "FINDIFF_NOTICE"

type Notice struct {
	DatabaseID string
	Kind       string // shown as change_type, e.g. EXPECTED_CHANGE_MISSED
	Table      string // empty = the whole database
	Title      string
	Text       string
}

// SendNotice delivers a notice through the alert channels and rules.
func (d *Dispatcher) SendNotice(ctx context.Context, n Notice) {
	env := n.DatabaseID
	if db, err := d.store.GetMonitoredDatabase(ctx, n.DatabaseID); err == nil && db != nil {
		env = db.Name
	}
	table := n.Table
	if table == "" {
		table = env
	}
	id := n.DatabaseID
	d.DispatchBatch(ctx, []EventContext{{
		DatabaseID: n.DatabaseID,
		Payload: Payload{
			Event: EventNotice, Environment: env, TableLabel: table, TableRaw: table, ChangeType: n.Kind,
			Changes: []ChangeField{{ColumnLabel: n.Title, NewValue: n.Text}}, Timestamp: time.Now().UTC(),
		},
	}}, &id)
}

func (p Payload) noticeTitle() string {
	if len(p.Changes) == 0 {
		return p.ChangeType
	}
	return fmt.Sprintf("%s (%s)", p.Changes[0].ColumnLabel, p.Environment)
}

func formatNotice(p Payload) string {
	text := ""
	if len(p.Changes) > 0 {
		text = p.Changes[0].NewValue
	}
	return fmt.Sprintf("*%s*\n%s\n", p.noticeTitle(), text)
}

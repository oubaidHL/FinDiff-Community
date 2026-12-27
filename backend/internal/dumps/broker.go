// SPDX-License-Identifier: AGPL-3.0-only

package dumps

import (
	"sync"

	"github.com/networkini/findiff/backend/internal/store"
)

type Progress struct {
	TablesTotal  int    `json:"tables_total"`
	TablesDone   int    `json:"tables_done"`
	RowsDone     int64  `json:"rows_done"`
	CurrentTable string `json:"current_table"`
}

// Event is one live update for a job.
type Event struct {
	Type     string         `json:"type"` // log, progress, status, done
	Log      *store.DumpLog `json:"log,omitempty"`
	Progress *Progress      `json:"progress,omitempty"`
	Status   string         `json:"status,omitempty"`
	Error    string         `json:"error,omitempty"`
	Job      *store.DumpJob `json:"job,omitempty"`
}

// Broker fans job events out to SSE subscribers. Delivery is best effort: a
// subscriber that cannot keep up is dropped (its channel is closed) and is
// expected to reconnect, replaying missed log lines from the store by sequence
// number. Nothing is lost, because logs are persisted before they are published.
type Broker struct {
	mu   sync.Mutex
	subs map[string]map[chan Event]struct{}
}

func NewBroker() *Broker { return &Broker{subs: map[string]map[chan Event]struct{}{}} }

// Subscribe returns a channel of events for the job and a function to unsubscribe.
func (b *Broker) Subscribe(jobID string) (<-chan Event, func()) {
	ch := make(chan Event, 256)
	b.mu.Lock()
	if b.subs[jobID] == nil {
		b.subs[jobID] = map[chan Event]struct{}{}
	}
	b.subs[jobID][ch] = struct{}{}
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if _, ok := b.subs[jobID][ch]; ok {
			delete(b.subs[jobID], ch)
			close(ch)
		}
		if len(b.subs[jobID]) == 0 {
			delete(b.subs, jobID)
		}
	}
}

func (b *Broker) Publish(jobID string, ev Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs[jobID] {
		select {
		case ch <- ev:
		default:
			// Too slow: drop the subscriber so it reconnects and replays from the store.
			delete(b.subs[jobID], ch)
			close(ch)
		}
	}
	if len(b.subs[jobID]) == 0 {
		delete(b.subs, jobID)
	}
}

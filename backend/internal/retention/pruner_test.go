// SPDX-License-Identifier: AGPL-3.0-only

package retention

import (
	"context"
	"testing"
	"time"

	"github.com/networkini/findiff/backend/internal/ai"
	"github.com/networkini/findiff/backend/internal/store"
)

func TestPruneKeepsTheNewestSnapshotOfEachTable(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	db, _ := st.CreateMonitoredDatabase(ctx, store.MonitoredDatabase{Name: "d", EngineType: "sqlite", ConnectionStringEncrypted: "x"})

	old := time.Now().UTC().AddDate(0, 0, -200).Format("2006-01-02 15:04:05")
	add := func(id, table, at string) {
		if err := st.CreateSnapshot(ctx, id, db, table, "h", nil, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB().Exec(`UPDATE snapshots SET created_at = ? WHERE id = ?`, at, id); err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB().Exec(`INSERT INTO snapshot_rows (id, snapshot_id, row_key, row_hash, row_data_json) VALUES (?, ?, 'k', 'h', '{}')`, "r"+id, id); err != nil {
			t.Fatal(err)
		}
	}
	add("paused-1", "paused", old)
	add("paused-2", "paused", old) // same second: the later one is the newest
	add("live-1", "live", old)
	add("live-2", "live", time.Now().UTC().Format("2006-01-02 15:04:05"))

	res, err := Prune(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if res.SnapshotsDeleted != 2 || res.SnapshotRowsDeleted != 2 {
		t.Fatalf("deleted %d snapshots and %d rows, want 2 and 2", res.SnapshotsDeleted, res.SnapshotRowsDeleted)
	}
	for table, want := range map[string]string{"paused": "paused-2", "live": "live-2"} {
		sn, err := st.GetLatestSnapshot(ctx, db, table)
		if err != nil || sn == nil || sn.ID != want {
			t.Fatalf("%s: latest is %+v (%v), want %s", table, sn, err, want)
		}
		if rows, _ := st.GetSnapshotRows(ctx, sn.ID); len(rows) != 1 {
			t.Fatalf("%s: the rows of the newest snapshot are gone", table)
		}
	}
}

func TestRetentionCountsInUTCWhateverTheTimeZone(t *testing.T) {
	defer func(l *time.Location) { time.Local = l }(time.Local)
	for _, hours := range []int{-11, 14} {
		time.Local = time.FixedZone("far", hours*3600)
		ctx := context.Background()
		st, err := store.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		db, _ := st.CreateMonitoredDatabase(ctx, store.MonitoredDatabase{Name: "d", EngineType: "sqlite", ConnectionStringEncrypted: "x"})
		svc := ai.NewService(st, nil, t.TempDir())
		days := 0
		if r, err := Prune(ctx, st); err != nil {
			t.Fatal(err)
		} else {
			days = r.RetentionDays
		}
		chatDays, _ := svc.ChatRetentionDays(ctx)
		now := time.Now().UTC()
		for name, off := range map[string]time.Duration{"keep": time.Hour, "drop": -time.Hour} {
			if err := st.InsertDiffEvent(ctx, &store.DiffEvent{DatabaseID: db, TableName: name, ChangeType: "INSERT", RowPrimaryKey: "1", DetectedAt: now.AddDate(0, 0, -days).Add(off)}); err != nil {
				t.Fatal(err)
			}
			id, err := st.CreateAIConversation(ctx, "u", name, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := st.DB().Exec(`UPDATE ai_conversations SET updated_at = ? WHERE id = ?`, now.AddDate(0, 0, -chatDays).Add(off).Format("2006-01-02 15:04:05"), id); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := Prune(ctx, st); err != nil {
			t.Fatal(err)
		}
		if _, err := PruneAIChat(ctx, st, svc); err != nil {
			t.Fatal(err)
		}
		evs, _ := st.ListDiffEvents(ctx, store.DiffEventFilter{})
		if len(evs) != 1 || evs[0].TableName != "keep" {
			t.Errorf("UTC%+d: changes left: %+v", hours, evs)
		}
		chats, _ := st.ListAIConversations(ctx, "u", false)
		if len(chats) != 1 || chats[0].Title != "keep" {
			t.Errorf("UTC%+d: conversations left: %+v", hours, chats)
		}
	}
}

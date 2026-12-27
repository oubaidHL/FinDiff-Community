// SPDX-License-Identifier: AGPL-3.0-only

package retention

import (
	"archive/zip"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/networkini/findiff/backend/internal/adapters/common"
	"github.com/networkini/findiff/backend/internal/store"
)

// ExportBeforePrune writes every diff_event about to be pruned to a zip
// archive (both CSV and JSON, so it's usable either by a spreadsheet or by
// a script) before Prune deletes them from SQLite.
func ExportBeforePrune(ctx context.Context, s *store.Store, cutoff time.Time, exportDir string) (string, error) {
	events, err := s.ListDiffEventsBefore(ctx, cutoff)
	if err != nil {
		return "", fmt.Errorf("querying diff_events to export: %w", err)
	}
	if len(events) == 0 {
		return "", nil
	}

	if err := os.MkdirAll(exportDir, 0o700); err != nil {
		return "", fmt.Errorf("creating export dir: %w", err)
	}

	comments, err := s.ListCommentsBefore(ctx, cutoff)
	if err != nil {
		return "", fmt.Errorf("querying comments to export: %w", err)
	}

	// The archive gets its name only when it is complete: a full disk must not leave a broken file
	// that looks like an archive. Leftovers of an earlier attempt are cleared first.
	old, _ := filepath.Glob(filepath.Join(exportDir, archivePrefix+"*"+unfinished))
	for _, name := range old {
		_ = os.Remove(name)
	}
	filename := filepath.Join(exportDir, archivePrefix+time.Now().Format("20060102-150405")+".zip")
	f, err := os.OpenFile(filename+unfinished, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", fmt.Errorf("creating export archive: %w", err)
	}
	err = writeArchive(toDisk(f), events, comments)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(filename+unfinished, filename)
	}
	if err != nil {
		_ = os.Remove(filename + unfinished)
		return "", err
	}
	return filename, nil
}

// toDisk is what an archive is written through; a test puts a full disk in its place.
var toDisk = func(f *os.File) io.Writer { return f }

// unfinished marks an archive that is still being written.
const unfinished = ".part"

// archivedEvent is a change with everything people wrote about it, which is deleted along with it.
type archivedEvent struct {
	store.DiffEvent
	Comments []store.EventComment
}

func writeArchive(w io.Writer, events []store.DiffEvent, comments map[string][]store.EventComment) error {
	zw := zip.NewWriter(w)

	jsonWriter, err := zw.Create("diff_events.json")
	if err != nil {
		return err
	}
	full := make([]archivedEvent, len(events))
	for i, e := range events {
		full[i] = archivedEvent{DiffEvent: e, Comments: comments[e.ID]}
		if full[i].Comments == nil {
			full[i].Comments = []store.EventComment{}
		}
	}
	if err := json.NewEncoder(jsonWriter).Encode(full); err != nil {
		return fmt.Errorf("writing json export: %w", err)
	}

	csvWriter, err := zw.Create("diff_events.csv")
	if err != nil {
		return err
	}
	cw := csv.NewWriter(csvWriter)
	_ = cw.Write([]string{"id", "database_id", "table_name", "category_position", "change_type", "row_primary_key", "old_values_json", "new_values_json", "detected_at",
		"review_status", "assignee", "ticket", "acknowledged_by", "comments"})
	for _, e := range events {
		var said []string
		for _, c := range comments[e.ID] {
			said = append(said, fmt.Sprintf("%s, %s: %s", c.CreatedAt.UTC().Format(time.RFC3339), c.Author, c.Body))
		}
		_ = cw.Write([]string{e.ID, e.DatabaseID, e.TableName, e.CategoryPosition, e.ChangeType, e.RowPrimaryKey, e.OldValuesJSON, e.NewValuesJSON, e.DetectedAt.Format(time.RFC3339),
			e.ReviewStatus, common.CSVSafe(e.Assignee), common.CSVSafe(e.TicketRef), common.CSVSafe(e.AcknowledgedBy), common.CSVSafe(strings.Join(said, "\n"))})
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		return fmt.Errorf("writing csv export: %w", err)
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("closing export archive: %w", err)
	}
	return nil
}

// SPDX-License-Identifier: AGPL-3.0-only

package dumps

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"

	"github.com/networkini/findiff/backend/internal/dumpfmt"
	"github.com/networkini/findiff/backend/internal/store"
)

// Upload stores a dump produced elsewhere (e.g. downloaded from another
// FinDiff). It is validated end to end while being received and only kept if
// complete and intact; on disk it is encrypted like any other dump.
func (s *Service) Upload(ctx context.Context, r io.Reader, createdBy string) (string, error) {
	jobID := store.NewID()
	name := jobID + ".fdump"
	partPath := s.filePath(name) + ".part"
	f, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	committed := false
	defer func() {
		f.Close()
		if !committed {
			_ = os.Remove(partPath)
		}
	}()

	bw := bufio.NewWriterSize(f, 256*1024)
	enc, err := s.box.EncryptWriter(bw)
	if err != nil {
		return "", err
	}

	// Everything the parser consumes is also written (encrypted) to disk.
	tee := io.TeeReader(r, enc)
	rd, err := dumpfmt.NewReader(tee)
	if err != nil {
		return "", fmt.Errorf("not a valid FinDiff dump: %w", err)
	}
	var tables int
	var rows int64
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		it, err := rd.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("invalid dump: %w", err)
		}
		if it.Kind == dumpfmt.ItemTrailer {
			tables, rows = it.Tables, it.Rows
		}
	}
	// Drain anything the gzip reader did not need so the stored copy is byte-complete.
	_, _ = io.Copy(io.Discard, tee)

	if err := enc.Close(); err != nil {
		return "", err
	}
	if err := bw.Flush(); err != nil {
		return "", err
	}
	if err := f.Sync(); err != nil {
		return "", err
	}
	st, _ := f.Stat()
	if err := os.Rename(partPath, s.filePath(name)); err != nil {
		return "", err
	}
	committed = true

	h := rd.Header()
	if _, err := s.store.CreateDumpJob(ctx, store.DumpJob{
		ID: jobID, Kind: store.DumpKindUpload, DatabaseName: h.Database, EngineType: h.Engine,
		Status: store.DumpSucceeded, FileName: name, FileBytes: st.Size(), CreatedBy: createdBy,
	}); err != nil {
		_ = os.Remove(s.filePath(name))
		return "", err
	}
	_ = s.store.UpdateDumpProgress(ctx, jobID, tables, tables, rows, "")
	_ = s.store.FinishDumpJob(ctx, jobID, store.DumpSucceeded, "", name, st.Size())
	_, _ = s.store.AppendDumpLog(ctx, jobID, "info", fmt.Sprintf("uploaded dump verified: %d table(s), %d row(s), from %s (%s)", tables, rows, h.Database, h.Engine))
	return jobID, nil
}

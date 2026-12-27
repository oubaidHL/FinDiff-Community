// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// Dump job kinds and statuses.
const (
	DumpKindExport = "export"
	DumpKindImport = "import"
	DumpKindUpload = "upload"
	DumpKindSend   = "send" // copy of a finished dump to a remote destination

	DumpQueued    = "queued"
	DumpRunning   = "running"
	DumpSucceeded = "succeeded"
	DumpFailed    = "failed"
	DumpCancelled = "cancelled"
)

type DumpJob struct {
	ID           string     `json:"id"`
	Kind         string     `json:"kind"`
	DatabaseID   string     `json:"database_id"`
	DatabaseName string     `json:"database_name"`
	EngineType   string     `json:"engine_type"`
	Status       string     `json:"status"`
	OptionsJSON  string     `json:"options_json"`
	TablesTotal  int        `json:"tables_total"`
	TablesDone   int        `json:"tables_done"`
	RowsDone     int64      `json:"rows_done"`
	CurrentTable string     `json:"current_table"`
	FileName     string     `json:"-"`
	HasFile      bool       `json:"has_file"`
	FileBytes    int64      `json:"file_bytes"`
	SourceJobID  string     `json:"source_job_id"`
	ScheduleID   string     `json:"schedule_id"`
	CreatedBy    string     `json:"created_by"`
	Error        string     `json:"error"`
	CreatedAt    time.Time  `json:"created_at"`
	StartedAt    *time.Time `json:"started_at"`
	FinishedAt   *time.Time `json:"finished_at"`
}

const dumpJobCols = `id, kind, database_id, database_name, engine_type, status, options_json, tables_total, tables_done, rows_done, current_table, file_name, file_bytes, source_job_id, schedule_id, created_by, error, created_at, started_at, finished_at`

func scanDumpJob(row rowScanner) (*DumpJob, error) {
	var j DumpJob
	var started, finished sql.NullTime
	if err := row.Scan(&j.ID, &j.Kind, &j.DatabaseID, &j.DatabaseName, &j.EngineType, &j.Status, &j.OptionsJSON, &j.TablesTotal, &j.TablesDone, &j.RowsDone, &j.CurrentTable, &j.FileName, &j.FileBytes, &j.SourceJobID, &j.ScheduleID, &j.CreatedBy, &j.Error, &j.CreatedAt, &started, &finished); err != nil {
		return nil, err
	}
	j.HasFile = j.FileName != ""
	if started.Valid {
		t := started.Time
		j.StartedAt = &t
	}
	if finished.Valid {
		t := finished.Time
		j.FinishedAt = &t
	}
	return &j, nil
}

func (s *Store) CreateDumpJob(ctx context.Context, j DumpJob) (string, error) {
	if j.ID == "" {
		j.ID = NewID()
	}
	if j.Status == "" {
		j.Status = DumpQueued
	}
	if j.OptionsJSON == "" {
		j.OptionsJSON = "{}"
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO dump_jobs (id, kind, database_id, database_name, engine_type, status, options_json, file_name, file_bytes, source_job_id, schedule_id, created_by, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		j.ID, j.Kind, j.DatabaseID, j.DatabaseName, j.EngineType, j.Status, j.OptionsJSON, j.FileName, j.FileBytes, j.SourceJobID, j.ScheduleID, j.CreatedBy, time.Now().UTC())
	if err != nil {
		return "", fmt.Errorf("creating dump job: %w", err)
	}
	return j.ID, nil
}

func (s *Store) GetDumpJob(ctx context.Context, id string) (*DumpJob, error) {
	j, err := scanDumpJob(s.db.QueryRowContext(ctx, `SELECT `+dumpJobCols+` FROM dump_jobs WHERE id = ?`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return j, err
}

// ListDumpJobs returns newest first. databaseID/kind/scheduleID filter when non-empty.
func (s *Store) ListDumpJobs(ctx context.Context, databaseID, kind, scheduleID string, limit int) ([]DumpJob, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := `SELECT ` + dumpJobCols + ` FROM dump_jobs WHERE 1=1`
	var args []any
	if databaseID != "" {
		q += ` AND database_id = ?`
		args = append(args, databaseID)
	}
	if kind != "" {
		q += ` AND kind = ?`
		args = append(args, kind)
	}
	if scheduleID != "" {
		q += ` AND schedule_id = ?`
		args = append(args, scheduleID)
	}
	q += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("listing dump jobs: %w", err)
	}
	defer rows.Close()
	out := make([]DumpJob, 0)
	for rows.Next() {
		j, err := scanDumpJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *j)
	}
	return out, rows.Err()
}

// LatestSucceededExport is the newest finished export of a database that still has its file.
func (s *Store) LatestSucceededExport(ctx context.Context, databaseID string) (*DumpJob, error) {
	j, err := scanDumpJob(s.db.QueryRowContext(ctx,
		`SELECT `+dumpJobCols+` FROM dump_jobs WHERE database_id = ? AND kind = 'export' AND status = 'succeeded' AND file_name <> '' ORDER BY finished_at DESC LIMIT 1`, databaseID))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return j, err
}

func (s *Store) UpdateDumpProgress(ctx context.Context, id string, tablesTotal, tablesDone int, rowsDone int64, currentTable string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE dump_jobs SET tables_total = ?, tables_done = ?, rows_done = ?, current_table = ? WHERE id = ?`,
		tablesTotal, tablesDone, rowsDone, currentTable, id)
	return err
}

func (s *Store) MarkDumpRunning(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE dump_jobs SET status = 'running', started_at = ? WHERE id = ?`, time.Now().UTC(), id)
	return err
}

// FinishDumpJob records the terminal state. It never overwrites a job that already finished,
// so a late "failed" from a cancelled goroutine cannot clobber "cancelled".
func (s *Store) FinishDumpJob(ctx context.Context, id, status, errMsg, fileName string, fileBytes int64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE dump_jobs SET status = ?, error = ?, file_name = CASE WHEN ? <> '' THEN ? ELSE file_name END, file_bytes = CASE WHEN ? > 0 THEN ? ELSE file_bytes END, current_table = '', finished_at = ?
		 WHERE id = ? AND status IN ('queued', 'running')`,
		status, errMsg, fileName, fileName, fileBytes, fileBytes, time.Now().UTC(), id)
	return err
}

// FailInterruptedDumpJobs marks jobs left queued/running by a crash or restart as failed.
func (s *Store) FailInterruptedDumpJobs(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE dump_jobs SET status = 'failed', error = 'interrupted by a server restart', finished_at = ? WHERE status IN ('queued', 'running')`, time.Now().UTC())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) DeleteDumpJob(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM dump_job_logs WHERE job_id = ?`,
		`DELETE FROM dump_shares WHERE job_id = ?`,
		`DELETE FROM dump_jobs WHERE id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return fmt.Errorf("deleting dump job: %w", err)
		}
	}
	return tx.Commit()
}

type DumpLog struct {
	Seq     int       `json:"seq"`
	TS      time.Time `json:"ts"`
	Level   string    `json:"level"`
	Message string    `json:"message"`
}

// AppendDumpLog stores one line and returns its sequence number (1-based, per job).
func (s *Store) AppendDumpLog(ctx context.Context, jobID, level, message string) (DumpLog, error) {
	l := DumpLog{TS: time.Now().UTC(), Level: level, Message: message}
	err := s.db.QueryRowContext(ctx,
		`INSERT INTO dump_job_logs (job_id, seq, ts, level, message)
		 VALUES (?1, COALESCE((SELECT MAX(seq) FROM dump_job_logs WHERE job_id = ?1), 0) + 1, ?2, ?3, ?4) RETURNING seq`,
		jobID, l.TS, level, message).Scan(&l.Seq)
	return l, err
}

func (s *Store) ListDumpLogs(ctx context.Context, jobID string, afterSeq, limit int) ([]DumpLog, error) {
	if limit <= 0 || limit > 5000 {
		limit = 1000
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT seq, ts, level, message FROM dump_job_logs WHERE job_id = ? AND seq > ? ORDER BY seq LIMIT ?`, jobID, afterSeq, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]DumpLog, 0)
	for rows.Next() {
		var l DumpLog
		if err := rows.Scan(&l.Seq, &l.TS, &l.Level, &l.Message); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// --- import connection (write access) -------------------------------------

func (s *Store) GetImportConnection(ctx context.Context, databaseID string) (string, error) {
	var enc string
	err := s.db.QueryRowContext(ctx, `SELECT import_connection_string_encrypted FROM monitored_databases WHERE id = ?`, databaseID).Scan(&enc)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return enc, err
}

// SetImportConnection stores the encrypted write connection; empty disables import.
func (s *Store) SetImportConnection(ctx context.Context, databaseID, enc string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE monitored_databases SET import_connection_string_encrypted = ? WHERE id = ?`, enc, databaseID)
	return err
}

// --- schedules ----------------------------------------------------------------

type DumpSchedule struct {
	ID               string     `json:"id"`
	Name             string     `json:"name"`
	Kind             string     `json:"kind"`
	DatabaseID       string     `json:"database_id"`
	SourceDatabaseID string     `json:"source_database_id"`
	OptionsJSON      string     `json:"options_json"`
	IntervalMinutes  int        `json:"interval_minutes"`
	KeepLast         int        `json:"keep_last"`
	Enabled          bool       `json:"enabled"`
	NextRunAt        time.Time  `json:"next_run_at"`
	LastRunAt        *time.Time `json:"last_run_at"`
	LastJobID        string     `json:"last_job_id"`
	LastStatus       string     `json:"last_status"`
	CreatedBy        string     `json:"created_by"`
	CreatedAt        time.Time  `json:"created_at"`
}

const dumpScheduleCols = `id, name, kind, database_id, source_database_id, options_json, interval_minutes, keep_last, enabled, next_run_at, last_run_at, last_job_id, last_status, created_by, created_at`

func scanDumpSchedule(row rowScanner) (*DumpSchedule, error) {
	var d DumpSchedule
	var enabled int
	var last sql.NullTime
	if err := row.Scan(&d.ID, &d.Name, &d.Kind, &d.DatabaseID, &d.SourceDatabaseID, &d.OptionsJSON, &d.IntervalMinutes, &d.KeepLast, &enabled, &d.NextRunAt, &last, &d.LastJobID, &d.LastStatus, &d.CreatedBy, &d.CreatedAt); err != nil {
		return nil, err
	}
	d.Enabled = enabled != 0
	if last.Valid {
		t := last.Time
		d.LastRunAt = &t
	}
	return &d, nil
}

func (s *Store) CreateDumpSchedule(ctx context.Context, d DumpSchedule) (string, error) {
	id := NewID()
	if d.OptionsJSON == "" {
		d.OptionsJSON = "{}"
	}
	now := time.Now().UTC()
	if d.NextRunAt.IsZero() {
		d.NextRunAt = now.Add(time.Duration(d.IntervalMinutes) * time.Minute)
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO dump_schedules (id, name, kind, database_id, source_database_id, options_json, interval_minutes, keep_last, enabled, next_run_at, created_by, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, d.Name, d.Kind, d.DatabaseID, d.SourceDatabaseID, d.OptionsJSON, d.IntervalMinutes, d.KeepLast, boolToInt(d.Enabled), d.NextRunAt.UTC(), d.CreatedBy, now)
	if err != nil {
		return "", fmt.Errorf("creating dump schedule: %w", err)
	}
	return id, nil
}

func (s *Store) GetDumpSchedule(ctx context.Context, id string) (*DumpSchedule, error) {
	d, err := scanDumpSchedule(s.db.QueryRowContext(ctx, `SELECT `+dumpScheduleCols+` FROM dump_schedules WHERE id = ?`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return d, err
}

func (s *Store) ListDumpSchedules(ctx context.Context) ([]DumpSchedule, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+dumpScheduleCols+` FROM dump_schedules ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]DumpSchedule, 0)
	for rows.Next() {
		d, err := scanDumpSchedule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

func (s *Store) ListDueDumpSchedules(ctx context.Context, now time.Time) ([]DumpSchedule, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+dumpScheduleCols+` FROM dump_schedules WHERE enabled = 1 AND next_run_at <= ? ORDER BY next_run_at`, now.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]DumpSchedule, 0)
	for rows.Next() {
		d, err := scanDumpSchedule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

func (s *Store) UpdateDumpSchedule(ctx context.Context, d DumpSchedule) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE dump_schedules SET name = ?, options_json = ?, interval_minutes = ?, keep_last = ?, enabled = ? WHERE id = ?`,
		d.Name, d.OptionsJSON, d.IntervalMinutes, d.KeepLast, boolToInt(d.Enabled), d.ID)
	return err
}

// RecordDumpScheduleRun advances the schedule after it fired; nextRunAt is computed by the caller.
func (s *Store) RecordDumpScheduleRun(ctx context.Context, id, jobID, status string, nextRunAt time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE dump_schedules SET last_run_at = ?, last_job_id = ?, last_status = ?, next_run_at = ? WHERE id = ?`,
		time.Now().UTC(), jobID, status, nextRunAt.UTC(), id)
	return err
}

func (s *Store) SetDumpScheduleStatus(ctx context.Context, id, status string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE dump_schedules SET last_status = ? WHERE id = ?`, status, id)
	return err
}

func (s *Store) DeleteDumpSchedule(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM dump_schedules WHERE id = ?`, id)
	return err
}

// --- shares -------------------------------------------------------------------

type DumpShare struct {
	ID             string     `json:"id"`
	JobID          string     `json:"job_id"`
	TokenHash      string     `json:"-"`
	RecipientEmail string     `json:"recipient_email"`
	ExpiresAt      time.Time  `json:"expires_at"`
	MaxDownloads   int        `json:"max_downloads"`
	Downloads      int        `json:"downloads"`
	CodeHash       string     `json:"-"`
	CodeExpiresAt  *time.Time `json:"-"`
	CodeAttempts   int        `json:"-"`
	RevokedAt      *time.Time `json:"revoked_at"`
	CreatedBy      string     `json:"created_by"`
	CreatedAt      time.Time  `json:"created_at"`
}

const dumpShareCols = `id, job_id, token_hash, recipient_email, expires_at, max_downloads, downloads, code_hash, code_expires_at, code_attempts, revoked_at, created_by, created_at`

func scanDumpShare(row rowScanner) (*DumpShare, error) {
	var sh DumpShare
	var codeExp, revoked sql.NullTime
	if err := row.Scan(&sh.ID, &sh.JobID, &sh.TokenHash, &sh.RecipientEmail, &sh.ExpiresAt, &sh.MaxDownloads, &sh.Downloads, &sh.CodeHash, &codeExp, &sh.CodeAttempts, &revoked, &sh.CreatedBy, &sh.CreatedAt); err != nil {
		return nil, err
	}
	if codeExp.Valid {
		t := codeExp.Time
		sh.CodeExpiresAt = &t
	}
	if revoked.Valid {
		t := revoked.Time
		sh.RevokedAt = &t
	}
	return &sh, nil
}

func (s *Store) CreateDumpShare(ctx context.Context, sh DumpShare) (string, error) {
	id := NewID()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO dump_shares (id, job_id, token_hash, recipient_email, expires_at, max_downloads, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, sh.JobID, sh.TokenHash, sh.RecipientEmail, sh.ExpiresAt.UTC(), sh.MaxDownloads, sh.CreatedBy, time.Now().UTC())
	if err != nil {
		return "", fmt.Errorf("creating dump share: %w", err)
	}
	return id, nil
}

func (s *Store) GetDumpShareByTokenHash(ctx context.Context, hash string) (*DumpShare, error) {
	sh, err := scanDumpShare(s.db.QueryRowContext(ctx, `SELECT `+dumpShareCols+` FROM dump_shares WHERE token_hash = ?`, hash))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return sh, err
}

func (s *Store) GetDumpShare(ctx context.Context, id string) (*DumpShare, error) {
	sh, err := scanDumpShare(s.db.QueryRowContext(ctx, `SELECT `+dumpShareCols+` FROM dump_shares WHERE id = ?`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return sh, err
}

func (s *Store) ListDumpShares(ctx context.Context, jobID string) ([]DumpShare, error) {
	q := `SELECT ` + dumpShareCols + ` FROM dump_shares`
	var args []any
	if jobID != "" {
		q += ` WHERE job_id = ?`
		args = append(args, jobID)
	}
	q += ` ORDER BY created_at DESC`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]DumpShare, 0)
	for rows.Next() {
		sh, err := scanDumpShare(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *sh)
	}
	return out, rows.Err()
}

func (s *Store) RevokeDumpShare(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE dump_shares SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, time.Now().UTC(), id)
	return err
}

// SetDumpShareCode stores the hash of a freshly emailed code. The attempt counter goes on
// counting: a new code must not buy new guesses.
func (s *Store) SetDumpShareCode(ctx context.Context, id, codeHash string, expires time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE dump_shares SET code_hash = ?, code_expires_at = ? WHERE id = ?`, codeHash, expires.UTC(), id)
	return err
}

func (s *Store) BumpDumpShareCodeAttempts(ctx context.Context, id string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `UPDATE dump_shares SET code_attempts = code_attempts + 1 WHERE id = ? RETURNING code_attempts`, id).Scan(&n)
	return n, err
}

// AcceptDumpShareCode uses up a code that was entered correctly and forgets earlier typos.
// It returns false when the same code was already used by another request at the same moment.
func (s *Store) AcceptDumpShareCode(ctx context.Context, id, codeHash string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE dump_shares SET code_hash = '', code_expires_at = NULL, code_attempts = 0 WHERE id = ? AND code_hash = ?`, id, codeHash)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// BurnDumpShareCode makes the current code useless after too many wrong guesses. It keeps
// code_expires_at, which is what limits how soon another code can be requested.
func (s *Store) BurnDumpShareCode(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE dump_shares SET code_hash = '' WHERE id = ?`, id)
	return err
}

// ClearDumpShareCode forgets a code that could not be mailed, so another can be requested at once.
func (s *Store) ClearDumpShareCode(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE dump_shares SET code_hash = '', code_expires_at = NULL WHERE id = ?`, id)
	return err
}

// ConsumeDumpShareDownload atomically takes one download from a share if it is still valid.
// Returns false when expired, revoked, or out of downloads — the check and the increment are one
// statement so two concurrent requests cannot both take the last download.
func (s *Store) ConsumeDumpShareDownload(ctx context.Context, id string, now time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE dump_shares SET downloads = downloads + 1 WHERE id = ? AND revoked_at IS NULL AND expires_at > ? AND downloads < max_downloads`,
		id, now.UTC())
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

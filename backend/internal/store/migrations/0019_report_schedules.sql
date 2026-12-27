-- Scheduled compliance reports: the PDF for the previous full period (week or
-- calendar month) is generated and emailed on a fixed UTC schedule.
CREATE TABLE IF NOT EXISTS report_schedules (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    database_id TEXT NOT NULL,
    frequency TEXT NOT NULL,                -- weekly, monthly
    weekday INTEGER NOT NULL DEFAULT 1,     -- 0 = Sunday .. 6 (weekly)
    day_of_month INTEGER NOT NULL DEFAULT 1,-- 1..28 (monthly)
    hour_utc INTEGER NOT NULL DEFAULT 6,
    recipients_json TEXT NOT NULL DEFAULT '[]',
    enabled INTEGER NOT NULL DEFAULT 1,
    next_run_at DATETIME NOT NULL,
    last_run_at DATETIME,
    last_status TEXT NOT NULL DEFAULT 'PENDING',  -- PENDING, OK, ERROR
    last_error TEXT NOT NULL DEFAULT '',
    last_period TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL
);

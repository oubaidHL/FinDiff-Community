-- The watch over the optimizer statistics of each monitored database: its settings and the newest reading.
CREATE TABLE IF NOT EXISTS stats_watch (
    database_id TEXT PRIMARY KEY,
    settings_json TEXT NOT NULL DEFAULT '',   -- empty = defaults
    checked_at DATETIME,                      -- newest attempt
    read_at DATETIME,                         -- newest attempt that worked, the time of report_json
    last_error TEXT NOT NULL DEFAULT '',
    report_json TEXT NOT NULL DEFAULT ''
);

-- Problems that are open now. One that is gone is deleted; System Health keeps what was announced.
CREATE TABLE IF NOT EXISTS stats_findings (
    database_id TEXT NOT NULL,
    finding_key TEXT NOT NULL,
    kind TEXT NOT NULL,                       -- STATS_STALE, STATS_GATHER_FAILED, ...
    subject TEXT NOT NULL DEFAULT '',         -- table or job; empty = the whole database
    table_name TEXT NOT NULL DEFAULT '',
    seen TEXT NOT NULL,
    expected TEXT NOT NULL,
    first_seen_at DATETIME NOT NULL,
    alert_after DATETIME NOT NULL,
    alerted_at DATETIME,                      -- newest alert
    parts_json TEXT NOT NULL DEFAULT '{}',    -- for each part of the table: since when, and whether it was announced
    hidden_json TEXT NOT NULL DEFAULT '[]',   -- what could not be read when it was last seen
    PRIMARY KEY (database_id, finding_key)
);

-- No alerts about a kind of problem (empty = any) of a table or job (empty = any) until then.
CREATE TABLE IF NOT EXISTS stats_silences (
    id TEXT PRIMARY KEY,
    database_id TEXT NOT NULL,
    kind TEXT NOT NULL DEFAULT '',
    subject TEXT NOT NULL DEFAULT '',
    finding_key TEXT NOT NULL DEFAULT '',     -- one single problem instead
    until DATETIME NOT NULL,
    created_by TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_stats_silences_db ON stats_silences(database_id, until);

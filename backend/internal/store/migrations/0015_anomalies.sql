-- Unusual change activity flagged by internal/anomaly (volume spikes, changes
-- at unusual times of day), one row per finding.
CREATE TABLE IF NOT EXISTS anomalies (
    id TEXT PRIMARY KEY,
    database_id TEXT NOT NULL,
    table_name TEXT NOT NULL,
    kind TEXT NOT NULL,        -- ANOMALY_VOLUME_SPIKE, ANOMALY_UNUSUAL_HOUR
    observed REAL NOT NULL,
    typical REAL NOT NULL,     -- -1 when not applicable
    detail TEXT NOT NULL,
    detected_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_anomalies_db ON anomalies(database_id, detected_at);
CREATE INDEX IF NOT EXISTS idx_anomalies_lookup ON anomalies(database_id, table_name, kind, detected_at);

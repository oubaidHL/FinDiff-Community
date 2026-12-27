-- Where finished dumps can be copied: S3-compatible buckets, Azure Blob, SFTP/NAS, a mounted folder.
-- The settings (with their secrets) are stored encrypted with the master key.
CREATE TABLE IF NOT EXISTS dump_destinations (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    kind TEXT NOT NULL,
    config_encrypted TEXT NOT NULL,
    keep_last INTEGER NOT NULL DEFAULT 0,      -- remote retention per database; 0 keeps everything
    last_status TEXT NOT NULL DEFAULT '',      -- ok, error
    last_error TEXT NOT NULL DEFAULT '',
    last_at DATETIME,
    created_by TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL
);

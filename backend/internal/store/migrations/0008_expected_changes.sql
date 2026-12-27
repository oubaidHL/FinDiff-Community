-- Every detected change looks identical today whether it was a planned
-- quarterly rate reset or an unexplained Friday-afternoon edit. This lets
-- someone pre-declare a change window ("TBL_RATES will change around Oct 1
-- for the Q4 reset") so matching diff_events are flagged expected instead of
-- looking exactly like every unexpected one — cutting audit-review noise for
-- the changes that were already known about.
CREATE TABLE expected_changes (
    id TEXT PRIMARY KEY,
    database_id TEXT NOT NULL REFERENCES monitored_databases(id),
    table_name TEXT,               -- NULL = applies to any table in this database
    description TEXT NOT NULL,
    expected_from DATETIME NOT NULL,
    expected_to DATETIME NOT NULL,
    -- 'open': window not yet closed, no diff has matched it yet.
    -- 'matched': at least one diff_event has matched it (regardless of
    --   whether the window has since closed).
    -- 'expired': the window closed with zero matches — itself a useful
    --   compliance signal ("we predicted this change and it never happened").
    status TEXT NOT NULL CHECK(status IN ('open', 'matched', 'expired')) DEFAULT 'open',
    created_by TEXT,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX idx_expected_changes_lookup ON expected_changes(database_id, table_name, expected_from, expected_to);

ALTER TABLE diff_events ADD COLUMN expected INTEGER NOT NULL DEFAULT 0;
ALTER TABLE diff_events ADD COLUMN expected_change_id TEXT REFERENCES expected_changes(id);

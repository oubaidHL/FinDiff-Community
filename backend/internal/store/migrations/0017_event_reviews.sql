-- Review workflow for diff events. A row in event_reviews exists only once
-- someone acts on an event; an event with no row is implicitly 'open'.
CREATE TABLE IF NOT EXISTS event_reviews (
    event_id TEXT PRIMARY KEY,
    status TEXT NOT NULL DEFAULT 'open' CHECK(status IN ('open', 'acknowledged')),
    assignee TEXT NOT NULL DEFAULT '',
    ticket_ref TEXT NOT NULL DEFAULT '',
    acknowledged_by TEXT NOT NULL DEFAULT '',   -- who moved it to 'acknowledged'; kept through other edits, cleared on reopen
    updated_by TEXT NOT NULL DEFAULT '',        -- last editor of any field
    updated_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_event_reviews_assignee ON event_reviews(assignee);

CREATE TABLE IF NOT EXISTS event_comments (
    id TEXT PRIMARY KEY,
    event_id TEXT NOT NULL,
    author TEXT NOT NULL,
    body TEXT NOT NULL,
    created_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_event_comments_event ON event_comments(event_id, created_at);

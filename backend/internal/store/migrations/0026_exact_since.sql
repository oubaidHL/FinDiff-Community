-- When this database was first opened by a version that reads every value exactly and every table to
-- its end. Up to 1.1.1 MySQL FLOAT values were kept rounded, and tables with some kinds of keys were
-- read only in part, so what was stored before this moment is compared with more care.
-- Empty in a new installation, which has nothing from before.
INSERT OR IGNORE INTO app_settings (key, value)
    SELECT 'exact_since', CASE WHEN EXISTS (SELECT 1 FROM snapshots) THEN CURRENT_TIMESTAMP ELSE '' END;

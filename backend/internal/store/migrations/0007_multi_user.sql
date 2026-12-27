-- FinDiff was single-admin-only until now (one bootstrap user, no way to
-- add another from the UI, no self-service password change). This adds
-- just enough for a small team to share one instance without a full
-- roles/RBAC system: any authenticated user can invite another, and a
-- user created this way must change their temporary password on first
-- login before they can do anything else.
ALTER TABLE users ADD COLUMN must_change_password INTEGER NOT NULL DEFAULT 0;

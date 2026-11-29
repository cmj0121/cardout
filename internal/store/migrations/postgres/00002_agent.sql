-- +goose Up
ALTER TABLE cards ADD COLUMN lease_at        TEXT; -- last holder action
ALTER TABLE cards ADD COLUMN passed_at       TEXT;
ALTER TABLE cards ADD COLUMN verify_failures INTEGER NOT NULL DEFAULT 0;
ALTER TABLE cards ADD COLUMN merge_checks    INTEGER NOT NULL DEFAULT 0;
ALTER TABLE cards ADD COLUMN merge_due_at    TEXT;
UPDATE cards SET lease_at = pick_at WHERE pick_at IS NOT NULL;
CREATE TABLE repo_rules (
    repo      TEXT PRIMARY KEY REFERENCES repos(hash),
    rules     TEXT NOT NULL, -- JSON of Rules
    synced_at TEXT NOT NULL,
    synced_by TEXT NOT NULL  -- agent name
);
CREATE TABLE repo_rules_log (
    seq        BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    repo       TEXT NOT NULL REFERENCES repos(hash),
    at         TEXT NOT NULL,
    actor_kind TEXT NOT NULL,
    actor_name TEXT NOT NULL,
    old_rules  TEXT,          -- JSON, NULL on first sync
    new_rules  TEXT NOT NULL  -- JSON
);
CREATE INDEX repo_rules_log_repo ON repo_rules_log(repo, seq);

-- +goose Down
DROP TABLE repo_rules_log;
DROP TABLE repo_rules;
ALTER TABLE cards DROP COLUMN merge_due_at;
ALTER TABLE cards DROP COLUMN merge_checks;
ALTER TABLE cards DROP COLUMN verify_failures;
ALTER TABLE cards DROP COLUMN passed_at;
ALTER TABLE cards DROP COLUMN lease_at;

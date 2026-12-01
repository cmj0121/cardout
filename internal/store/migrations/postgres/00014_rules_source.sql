-- +goose Up
-- Where the rules in force came from: remote (the server read .cardout.yaml) or agent (repo_sync's
-- rules_yaml), backfilled from the last sync logged; and whether the last remote read found the
-- file on the default branch: present, missing, or NULL when never read.
ALTER TABLE repo_rules ADD COLUMN source TEXT NOT NULL DEFAULT 'remote';
UPDATE repo_rules SET source = coalesce(
    (SELECT l.source FROM repo_rules_log l WHERE l.repo = repo_rules.repo ORDER BY l.seq DESC LIMIT 1), 'remote');
ALTER TABLE repos ADD COLUMN rules_file TEXT;

-- +goose Down
ALTER TABLE repos DROP COLUMN rules_file;
ALTER TABLE repo_rules DROP COLUMN source;

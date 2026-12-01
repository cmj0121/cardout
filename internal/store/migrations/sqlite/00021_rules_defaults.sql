-- +goose Up
-- The home defaults an agent sent with repo_sync (defaults_yaml) and who sent them, NULL when none;
-- the repository's .cardout.yaml the rules in force were built from ('' when the default branch has
-- none, NULL on rows synced before this, which are rebuilt on their next sync); and the source of
-- each key in force (built-in, home or repo) as a JSON object, NULL on those older rows.
ALTER TABLE repo_rules ADD COLUMN text TEXT;
ALTER TABLE repo_rules ADD COLUMN defaults TEXT;
ALTER TABLE repo_rules ADD COLUMN defaults_by TEXT;
ALTER TABLE repo_rules ADD COLUMN sources TEXT;

-- +goose Down
ALTER TABLE repo_rules DROP COLUMN sources;
ALTER TABLE repo_rules DROP COLUMN defaults_by;
ALTER TABLE repo_rules DROP COLUMN defaults;
ALTER TABLE repo_rules DROP COLUMN text;

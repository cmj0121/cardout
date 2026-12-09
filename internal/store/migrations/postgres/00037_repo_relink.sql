-- +goose Up
-- A repository a workspace import brought in without a token or a GitHub App installation
-- needs re-linking; the first successful read clears it.
ALTER TABLE repos ADD COLUMN needs_relink BOOLEAN NOT NULL DEFAULT FALSE;

-- +goose Down
ALTER TABLE repos DROP COLUMN needs_relink;

-- +goose Up
-- The GitHub App installation linked to a workspace: the server reads the repositories it covers
-- with short-lived installation tokens, which are never stored. One installation serves at most
-- one workspace, and a workspace links at most one installation.
CREATE TABLE installations (
    installation_id INTEGER PRIMARY KEY,
    workspace_id    INTEGER NOT NULL UNIQUE REFERENCES workspaces(id) ON DELETE CASCADE,
    account         TEXT NOT NULL,
    created_at      TEXT NOT NULL
);

-- +goose Down
DROP TABLE installations;

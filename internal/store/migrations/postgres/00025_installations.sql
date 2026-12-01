-- +goose Up
-- The GitHub App installation linked to a workspace: the server reads the repositories it covers
-- with short-lived installation tokens, which are never stored. One installation serves at most
-- one workspace, and a workspace links at most one installation.
CREATE TABLE installations (
    installation_id BIGINT PRIMARY KEY,
    workspace_id    BIGINT NOT NULL UNIQUE REFERENCES workspaces(id) ON DELETE CASCADE,
    account         TEXT NOT NULL,
    created_at      TEXT NOT NULL
);
ALTER TABLE installations ENABLE ROW LEVEL SECURITY;
ALTER TABLE installations FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_scope ON installations
    USING (cardout_scope() IS NULL OR workspace_id = cardout_scope());

-- +goose Down
DROP TABLE installations;

-- +goose Up
-- A member's own agent tokens: bearer credentials for MCP and the API, of their own kind, never a
-- board session. The database keeps only the SHA-256 of each token. A token reaches its workspace
-- alone, with at most its access, and either every repository the member may reach (all_repos) or
-- the ones granted to it in repo_grants (subject_kind 'token', subject its id); what it may do is
-- also capped by the member's current role and grants. OAuth access tokens are agent tokens too.
CREATE TABLE agent_tokens (
    id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id BIGINT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id      BIGINT NOT NULL,
    login        TEXT NOT NULL,
    name         TEXT NOT NULL,
    token_hash   TEXT NOT NULL UNIQUE,
    access       TEXT NOT NULL CHECK (access IN ('read','write')),
    all_repos    BOOLEAN NOT NULL,
    created_at   TEXT NOT NULL,
    expires_at   TEXT NOT NULL,
    last_used_at TEXT
);
CREATE INDEX agent_tokens_member ON agent_tokens(workspace_id, user_id);
ALTER TABLE agent_tokens ENABLE ROW LEVEL SECURITY;
ALTER TABLE agent_tokens FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_scope ON agent_tokens
    USING (cardout_scope() IS NULL OR workspace_id = cardout_scope());
-- The member whose agent token wrote an event, beside the agent's name; '' for anyone else.
ALTER TABLE activity ADD COLUMN actor_member TEXT NOT NULL DEFAULT '';
-- OAuth access tokens were sessions (30 days, a board session lasts 7); they are agent tokens
-- now, so the old ones end and their clients sign in again.
DELETE FROM sessions WHERE (expires_at::timestamptz - created_at::timestamptz) > interval '8 days';

-- +goose Down
ALTER TABLE activity DROP COLUMN actor_member;
DROP TABLE agent_tokens;

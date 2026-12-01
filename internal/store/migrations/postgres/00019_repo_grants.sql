-- +goose Up
-- Which repositories a workspace member (or, later, an agent token) may read or write. Owners
-- and admins need none: they reach every repository of their workspace. A member or viewer sees
-- only the repositories granted here; a viewer reads even under a write grant. subject is the
-- member's GitHub user id, or the token's id.
CREATE TABLE repo_grants (
    workspace_id BIGINT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    subject_kind TEXT NOT NULL CHECK (subject_kind IN ('member','token')),
    subject      TEXT NOT NULL,
    repo         TEXT NOT NULL REFERENCES repos(hash) ON DELETE CASCADE,
    access       TEXT NOT NULL CHECK (access IN ('read','write')),
    PRIMARY KEY (workspace_id, subject_kind, subject, repo)
);
CREATE INDEX repo_grants_repo ON repo_grants(repo);
ALTER TABLE repo_grants ENABLE ROW LEVEL SECURITY;
ALTER TABLE repo_grants FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_scope ON repo_grants
    USING (cardout_scope() IS NULL OR workspace_id = cardout_scope());

-- +goose Down
DROP TABLE repo_grants;

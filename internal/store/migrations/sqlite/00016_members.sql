-- +goose Up
-- Who belongs to a workspace and as what. The default workspace has no rows yet: until members
-- are managed, everyone the server lets in owns it.
CREATE TABLE members (
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    login        TEXT NOT NULL,
    role         TEXT NOT NULL CHECK (role IN ('owner','admin','member','viewer')),
    PRIMARY KEY (workspace_id, login)
);
CREATE INDEX members_login ON members(login);

-- +goose Down
DROP TABLE members;

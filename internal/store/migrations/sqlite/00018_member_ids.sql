-- +goose Up
-- GitHub accounts and workspace members are identified by GitHub's numeric user id: a login can
-- be renamed and then taken by someone else. login stays for display and follows each sign-in.
-- A row from before this version has no id yet; it gets one when its login next signs in.
ALTER TABLE github_accounts ADD COLUMN user_id INTEGER;
CREATE UNIQUE INDEX github_accounts_user_id ON github_accounts(user_id) WHERE user_id IS NOT NULL;
CREATE TABLE members_new (
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    user_id      INTEGER,
    login        TEXT NOT NULL,
    role         TEXT NOT NULL CHECK (role IN ('owner','admin','member','viewer'))
);
INSERT INTO members_new (workspace_id, login, role) SELECT workspace_id, login, role FROM members;
DROP TABLE members;
ALTER TABLE members_new RENAME TO members;
CREATE INDEX members_login ON members(login);
CREATE UNIQUE INDEX members_user ON members(workspace_id, user_id);
CREATE UNIQUE INDEX members_pending ON members(workspace_id, login) WHERE user_id IS NULL;
CREATE INDEX members_user_id ON members(user_id);

-- +goose Down
-- Fails when one workspace has two members of the same login (one renamed, one new).
CREATE TABLE members_old (
    workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    login        TEXT NOT NULL,
    role         TEXT NOT NULL CHECK (role IN ('owner','admin','member','viewer')),
    PRIMARY KEY (workspace_id, login)
);
INSERT INTO members_old (workspace_id, login, role) SELECT workspace_id, login, role FROM members;
DROP TABLE members;
ALTER TABLE members_old RENAME TO members;
CREATE INDEX members_login ON members(login);
DROP INDEX github_accounts_user_id;
ALTER TABLE github_accounts DROP COLUMN user_id;

-- +goose Up
-- GitHub accounts and workspace members are identified by GitHub's numeric user id: a login can
-- be renamed and then taken by someone else. login stays for display and follows each sign-in.
-- A row from before this version has no id yet; it gets one when its login next signs in.
ALTER TABLE github_accounts ADD COLUMN user_id BIGINT;
CREATE UNIQUE INDEX github_accounts_user_id ON github_accounts(user_id) WHERE user_id IS NOT NULL;
ALTER TABLE members DROP CONSTRAINT members_pkey;
ALTER TABLE members ADD COLUMN user_id BIGINT;
CREATE UNIQUE INDEX members_user ON members(workspace_id, user_id);
CREATE UNIQUE INDEX members_pending ON members(workspace_id, login) WHERE user_id IS NULL;
CREATE INDEX members_user_id ON members(user_id);

-- +goose Down
-- Fails when one workspace has two members of the same login (one renamed, one new).
DROP INDEX members_user_id;
DROP INDEX members_pending;
DROP INDEX members_user;
ALTER TABLE members DROP COLUMN user_id;
ALTER TABLE members ADD PRIMARY KEY (workspace_id, login);
DROP INDEX github_accounts_user_id;
ALTER TABLE github_accounts DROP COLUMN user_id;

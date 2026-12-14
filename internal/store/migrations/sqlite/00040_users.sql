-- +goose Up
-- Everyone who has signed in, by GitHub's numeric user id, and whether a CardOut admin has
-- deactivated them. The row outlives the GitHub account, which forgetting the token deletes, so
-- signing in again cannot undo a deactivation. No row security, as github_accounts.
CREATE TABLE users (
    user_id          INTEGER PRIMARY KEY, -- GitHub's numeric user id
    login            TEXT NOT NULL,
    first_sign_in_at TEXT, -- NULL: before this version
    last_sign_in_at  TEXT,
    owner_email      TEXT NOT NULL DEFAULT '', -- the owner email the last sign-in was admitted under
    deactivated_at   TEXT,
    deactivated_by   TEXT
);
CREATE INDEX users_login ON users(login);
-- The GitHub user id each login of CARDOUT_ADMINS (lower case) is pinned to, so no one who takes
-- over the login becomes an admin.
CREATE TABLE admin_pins (login TEXT PRIMARY KEY, user_id BIGINT NOT NULL, pinned_at TEXT NOT NULL);
-- The accounts signed in before this version. One without a user id gets its row when it next signs in.
INSERT INTO users (user_id, login, owner_email)
SELECT a.user_id, a.login, COALESCE((SELECT s.owner_email FROM sessions s
    WHERE s.login = a.login AND s.owner_email <> '' ORDER BY s.created_at DESC, s.id_hash LIMIT 1), '')
FROM github_accounts a WHERE a.user_id IS NOT NULL;
-- Forgetting the token deletes the account but keeps its agent tokens: their newest names the rest.
INSERT INTO users (user_id, login)
SELECT t.user_id, t.login FROM agent_tokens t
WHERE t.id = (SELECT MAX(x.id) FROM agent_tokens x WHERE x.user_id = t.user_id)
    AND NOT EXISTS (SELECT 1 FROM users u WHERE u.user_id = t.user_id);

-- +goose Down
DROP TABLE admin_pins;
DROP TABLE users;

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
-- The accounts signed in before this version, each with the owner email of its newest session that
-- has one; one pass over each table. One without a user id gets its row when it next signs in.
INSERT INTO users (user_id, login, owner_email)
SELECT a.user_id, a.login, COALESCE(s.owner_email, '')
FROM github_accounts a
LEFT JOIN (SELECT login, owner_email, ROW_NUMBER() OVER (PARTITION BY login ORDER BY created_at DESC, id_hash) AS n
    FROM sessions WHERE owner_email <> '') s ON s.login = a.login AND s.n = 1
WHERE a.user_id IS NOT NULL;
-- Forgetting the token deletes the account but keeps its agent tokens: their newest names the rest.
INSERT INTO users (user_id, login)
SELECT t.user_id, t.login
FROM (SELECT user_id, MAX(id) AS id FROM agent_tokens WHERE user_id IS NOT NULL GROUP BY user_id) m
JOIN agent_tokens t ON t.id = m.id
WHERE NOT EXISTS (SELECT 1 FROM users u WHERE u.user_id = m.user_id);

-- +goose Down
DROP TABLE admin_pins;
DROP TABLE users;

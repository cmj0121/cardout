-- +goose Up
CREATE TABLE github_accounts (
    login       TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    avatar_url  TEXT NOT NULL,
    token_ct    BYTEA NOT NULL, -- sealed, AAD "github:" || login
    token_salt  BYTEA NOT NULL,
    token_nonce BYTEA NOT NULL,
    updated_at  TEXT NOT NULL
);
CREATE TABLE sessions (
    id_hash    TEXT PRIMARY KEY, -- hex SHA-256 of the cookie value
    login      TEXT NOT NULL REFERENCES github_accounts(login) ON DELETE CASCADE,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL
);
CREATE INDEX sessions_expires_at ON sessions(expires_at);
ALTER TABLE repos ADD COLUMN token_login TEXT REFERENCES github_accounts(login) ON DELETE SET NULL;

-- +goose Down
ALTER TABLE repos DROP COLUMN token_login;
DROP TABLE sessions;
DROP TABLE github_accounts;

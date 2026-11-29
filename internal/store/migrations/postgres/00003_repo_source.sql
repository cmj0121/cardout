-- +goose Up
ALTER TABLE repos ADD COLUMN url             TEXT;          -- canonical; NULL = legacy
ALTER TABLE repos ADD COLUMN token_cipher    BYTEA;
ALTER TABLE repos ADD COLUMN token_salt      BYTEA;
ALTER TABLE repos ADD COLUMN token_nonce     BYTEA;
ALTER TABLE repos ADD COLUMN default_branch  TEXT;
ALTER TABLE repos ADD COLUMN read_status     TEXT NOT NULL DEFAULT 'unknown'
    CHECK (read_status IN ('unknown','ok','unreadable'));
ALTER TABLE repos ADD COLUMN last_read_error TEXT;
ALTER TABLE repos ADD COLUMN last_read_at    TEXT;
ALTER TABLE repos ADD COLUMN cursor_sha      TEXT;
ALTER TABLE repos ADD COLUMN cursor_at       TEXT;
ALTER TABLE repos ADD COLUMN rules_hash      TEXT;
ALTER TABLE repos ADD COLUMN last_check_at   TEXT;          -- per-repo mergeInterval gate
ALTER TABLE cards ADD COLUMN verify_base     TEXT;          -- default-branch head when the card entered verifying
CREATE UNIQUE INDEX repos_url ON repos(url) WHERE url IS NOT NULL;
ALTER TABLE repo_rules_log ADD COLUMN source TEXT NOT NULL DEFAULT 'agent';

-- +goose Down
DROP INDEX repos_url;
ALTER TABLE repo_rules_log DROP COLUMN source;
ALTER TABLE cards DROP COLUMN verify_base;
ALTER TABLE repos DROP COLUMN last_check_at;
ALTER TABLE repos DROP COLUMN rules_hash;
ALTER TABLE repos DROP COLUMN cursor_at;
ALTER TABLE repos DROP COLUMN cursor_sha;
ALTER TABLE repos DROP COLUMN last_read_at;
ALTER TABLE repos DROP COLUMN last_read_error;
ALTER TABLE repos DROP COLUMN read_status;
ALTER TABLE repos DROP COLUMN default_branch;
ALTER TABLE repos DROP COLUMN token_nonce;
ALTER TABLE repos DROP COLUMN token_salt;
ALTER TABLE repos DROP COLUMN token_cipher;
ALTER TABLE repos DROP COLUMN url;

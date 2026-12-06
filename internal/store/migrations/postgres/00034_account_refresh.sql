-- +goose Up
-- An expiring GitHub user token (a GitHub App's) with the refresh token that renews it; NULL when
-- the token does not expire. The refresh token is sealed like token_ct, AAD "github-refresh:" || login.
ALTER TABLE github_accounts ADD COLUMN token_expires_at TEXT;
ALTER TABLE github_accounts ADD COLUMN refresh_ct BYTEA;
ALTER TABLE github_accounts ADD COLUMN refresh_salt BYTEA;
ALTER TABLE github_accounts ADD COLUMN refresh_nonce BYTEA;
ALTER TABLE github_accounts ADD COLUMN refresh_expires_at TEXT;

-- +goose Down
ALTER TABLE github_accounts DROP COLUMN refresh_expires_at;
ALTER TABLE github_accounts DROP COLUMN refresh_nonce;
ALTER TABLE github_accounts DROP COLUMN refresh_salt;
ALTER TABLE github_accounts DROP COLUMN refresh_ct;
ALTER TABLE github_accounts DROP COLUMN token_expires_at;

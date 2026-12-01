-- +goose Up
-- How a repository's token is sealed: 1 with the master secret, bound to the repo hash (before
-- workspace data keys); 2 with its workspace's data key (workspaces.key_cipher), bound to the
-- workspace and the hash. The server re-seals version 1 tokens at start when CARDOUT_SECRET is set.
ALTER TABLE repos ADD COLUMN token_version INTEGER NOT NULL DEFAULT 1 CHECK (token_version IN (1, 2));

-- +goose Down
-- A version 2 token cannot be read once the column is gone; set it again on the board.
UPDATE repos SET token_cipher = NULL, token_salt = NULL, token_nonce = NULL WHERE token_version = 2;
ALTER TABLE repos DROP COLUMN token_version;

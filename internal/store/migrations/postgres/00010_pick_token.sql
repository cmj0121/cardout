-- +goose Up
-- The SHA-256 (hex) of the token handed to the card's holder at its pick; NULL when nobody holds
-- it or the pick predates tokens. The token itself is never stored.
ALTER TABLE cards ADD COLUMN pick_token_hash TEXT;

-- +goose Down
ALTER TABLE cards DROP COLUMN pick_token_hash;

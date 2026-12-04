-- +goose Up
-- Why the server put a card in blocked; NULL whenever the card is not blocked.
ALTER TABLE cards ADD COLUMN block_cause TEXT;

-- +goose Down
ALTER TABLE cards DROP COLUMN block_cause;

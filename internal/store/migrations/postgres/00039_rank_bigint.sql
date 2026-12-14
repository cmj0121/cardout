-- +goose Up
-- Ranks are sparse: a card goes 65536 past an end or halfway between its neighbours, so a
-- repository filed into for long outgrows a 32-bit rank.
ALTER TABLE cards ALTER COLUMN rank TYPE BIGINT;

-- +goose Down
ALTER TABLE cards ALTER COLUMN rank TYPE INTEGER;

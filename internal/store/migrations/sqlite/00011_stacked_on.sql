-- +goose Up
-- The card a card's branch is stacked on: the merge check waits while that base is not merged.
ALTER TABLE cards ADD COLUMN stacked_on TEXT;

-- +goose Down
ALTER TABLE cards DROP COLUMN stacked_on;

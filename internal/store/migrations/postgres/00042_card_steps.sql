-- +goose Up
-- A card's own agent, model and skills per step, as JSON; NULL when it sets none.
ALTER TABLE cards ADD COLUMN steps TEXT;

-- +goose Down
ALTER TABLE cards DROP COLUMN steps;

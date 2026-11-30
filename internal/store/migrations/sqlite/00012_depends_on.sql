-- +goose Up
-- The cards a card waits on, as a JSON array of keys: it is not dispatched until each has passed or merged.
ALTER TABLE cards ADD COLUMN depends_on TEXT;

-- +goose Down
ALTER TABLE cards DROP COLUMN depends_on;

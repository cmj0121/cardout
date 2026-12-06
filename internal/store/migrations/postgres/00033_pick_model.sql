-- +goose Up
-- The model the card's holder reported at its pick; NULL when nobody holds it or none was given.
ALTER TABLE cards ADD COLUMN pick_model TEXT;

-- +goose Down
ALTER TABLE cards DROP COLUMN pick_model;

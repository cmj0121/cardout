-- +goose Up
-- The agent name prefix that may pick the card and the model its sub-agent uses; NULL = no preference.
ALTER TABLE cards ADD COLUMN agent TEXT;
ALTER TABLE cards ADD COLUMN model TEXT;

-- +goose Down
ALTER TABLE cards DROP COLUMN model;
ALTER TABLE cards DROP COLUMN agent;

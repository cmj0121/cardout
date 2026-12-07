-- +goose Up
-- A routine task starts over from initial after each round; round counts the rounds it finished.
ALTER TABLE cards ADD COLUMN routine BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE cards ADD COLUMN round INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE cards DROP COLUMN round;
ALTER TABLE cards DROP COLUMN routine;

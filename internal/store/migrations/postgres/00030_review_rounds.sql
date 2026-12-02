-- +goose Up
-- How many times a card's pull request got "Request changes" since it last left blocked.
ALTER TABLE cards ADD COLUMN review_rounds INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE cards DROP COLUMN review_rounds;

-- +goose Up
-- Whether a CardOut admin has approved the repository: who asked for the review and when, and who
-- decided and when. A repository from before this version counts as approved.
ALTER TABLE repos ADD COLUMN review TEXT NOT NULL DEFAULT 'approved' CHECK (review IN ('pending','approved','rejected'));
ALTER TABLE repos ADD COLUMN review_requested_by TEXT; -- NULL, as the rest: never reviewed
ALTER TABLE repos ADD COLUMN review_requested_at TEXT;
ALTER TABLE repos ADD COLUMN reviewed_by TEXT;
ALTER TABLE repos ADD COLUMN reviewed_at TEXT;

-- +goose Down
ALTER TABLE repos DROP COLUMN reviewed_at;
ALTER TABLE repos DROP COLUMN reviewed_by;
ALTER TABLE repos DROP COLUMN review_requested_at;
ALTER TABLE repos DROP COLUMN review_requested_by;
ALTER TABLE repos DROP COLUMN review;

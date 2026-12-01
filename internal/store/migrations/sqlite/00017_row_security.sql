-- +goose Up
-- PostgreSQL's row-level security has no SQLite counterpart: SQLite holds only the default
-- workspace. This version keeps the two schemas' numbers in step.
SELECT 1;

-- +goose Down
SELECT 1;

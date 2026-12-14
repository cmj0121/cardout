-- +goose Up
-- PostgreSQL widens cards.rank to BIGINT for the sparse ranks; SQLite's INTEGER already holds
-- 64 bits, so this only keeps the two version numbers in step.
SELECT 1;

-- +goose Down
SELECT 1;

-- +goose Up
-- The leader's fencing epoch, one row. A process that takes the PostgreSQL leader lock bumps it and
-- every write it makes checks it, so an old leader that lost the lock can no longer commit. SQLite's
-- file lock cannot be lost, so SQLite keeps the row but never reads it.
CREATE TABLE leader_fence (
    id    INTEGER PRIMARY KEY CHECK (id = 1),
    epoch BIGINT NOT NULL
);
INSERT INTO leader_fence (id, epoch) VALUES (1, 0);

-- +goose Down
DROP TABLE leader_fence;

-- +goose Up
-- A card keeps its latest queue event and its latest move into blocked, so a list reads them
-- without loading the activity log.
ALTER TABLE cards ADD COLUMN queue_at TEXT;
ALTER TABLE cards ADD COLUMN queue_actor_kind TEXT;
ALTER TABLE cards ADD COLUMN queue_actor_name TEXT;
ALTER TABLE cards ADD COLUMN block_at TEXT;
ALTER TABLE cards ADD COLUMN block_actor_kind TEXT;
ALTER TABLE cards ADD COLUMN block_actor_name TEXT;
ALTER TABLE cards ADD COLUMN block_text TEXT;

UPDATE cards SET (queue_at, queue_actor_kind, queue_actor_name) = (
    SELECT at, actor_kind, actor_name FROM activity
    WHERE card = cards.key AND kind = 'queue' ORDER BY seq DESC LIMIT 1);

UPDATE cards SET (block_at, block_actor_kind, block_actor_name, block_text) = (
    SELECT at, actor_kind, actor_name, text FROM activity
    WHERE card = cards.key AND to_status = 'blocked' ORDER BY seq DESC LIMIT 1);

-- +goose Down
ALTER TABLE cards DROP COLUMN block_text;
ALTER TABLE cards DROP COLUMN block_actor_name;
ALTER TABLE cards DROP COLUMN block_actor_kind;
ALTER TABLE cards DROP COLUMN block_at;
ALTER TABLE cards DROP COLUMN queue_actor_name;
ALTER TABLE cards DROP COLUMN queue_actor_kind;
ALTER TABLE cards DROP COLUMN queue_at;

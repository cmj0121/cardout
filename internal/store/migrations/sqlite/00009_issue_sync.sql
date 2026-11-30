-- +goose Up
-- The sync of a card to its GitHub issue: the last activity seq written (or skipped), and the
-- failure of the last attempt with the attempts so far and when the next one is due.
ALTER TABLE cards ADD COLUMN issue_sync_seq BIGINT NOT NULL DEFAULT 0;
ALTER TABLE cards ADD COLUMN issue_sync_error TEXT;
ALTER TABLE cards ADD COLUMN issue_sync_attempts INTEGER NOT NULL DEFAULT 0;
ALTER TABLE cards ADD COLUMN issue_sync_at TEXT;
-- Cards linked before the sync existed start after their last event: nothing old is written.
UPDATE cards SET issue_sync_seq = COALESCE((SELECT MAX(a.seq) FROM activity a WHERE a.card = cards.key), 0)
    WHERE issue_number IS NOT NULL;

-- +goose Down
ALTER TABLE cards DROP COLUMN issue_sync_at;
ALTER TABLE cards DROP COLUMN issue_sync_attempts;
ALTER TABLE cards DROP COLUMN issue_sync_error;
ALTER TABLE cards DROP COLUMN issue_sync_seq;

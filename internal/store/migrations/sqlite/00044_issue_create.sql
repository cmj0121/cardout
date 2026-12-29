-- +goose Up
-- issue_nonce: random mark of a card that is to get an issue; NULL = none. Kept once linked.
ALTER TABLE cards ADD COLUMN issue_nonce TEXT;
-- issue_tried_at: when a create whose outcome is unknown was started; NULL = none.
ALTER TABLE cards ADD COLUMN issue_tried_at TEXT;
-- the cards waiting for their issue
CREATE INDEX cards_issue_waiting ON cards(repo, id) WHERE issue_nonce IS NOT NULL AND issue_number IS NULL;

-- +goose Down
-- A card still waiting for its issue forgets the failed creates, which would else be left on a card without one.
UPDATE cards SET issue_sync_error = NULL, issue_sync_attempts = 0, issue_sync_at = NULL
	WHERE issue_nonce IS NOT NULL AND issue_number IS NULL;
DROP INDEX cards_issue_waiting;
ALTER TABLE cards DROP COLUMN issue_tried_at;
ALTER TABLE cards DROP COLUMN issue_nonce;

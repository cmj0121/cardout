-- +goose Up
-- An epic or story with no card beneath it at all, closed ones included, is an empty goal: its
-- status is now its stored one, where it was derived as initial from no children before. Every
-- such goal not closed goes back to initial without a pick, so a stored merged or blocked that the
-- derived initial hid does not surface. The store's emptyGoal condition is the same.
UPDATE cards SET status = 'initial', passed_at = NULL, pick_at = NULL, pick_agent = NULL, lease_at = NULL, pick_token_hash = NULL
WHERE type IN ('epic', 'story') AND status <> 'closed'
    AND NOT EXISTS (SELECT 1 FROM cards AS c WHERE c.parent = cards.key);

-- +goose Down
-- Nothing to undo: older binaries derive an empty goal's status as initial whatever is stored.
SELECT 1;

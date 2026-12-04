-- +goose Up
-- Backfill the block cause of cards blocked before 00031 recorded it, from the event that last
-- moved each one to blocked. This is the only place a cause is read from event text; the server
-- records it directly from then on. A review limit is told apart by its system notice, logged
-- at the same time as the block, before the text: the block itself carries the reviewer's words.
-- Cards that are not blocked, or already have a cause, are left as they are.
UPDATE cards SET block_cause = COALESCE((
    SELECT CASE
        WHEN e.kind = 'fail' THEN 'retry_limit'
        WHEN EXISTS (
            SELECT 1 FROM activity n
            WHERE n.card = e.card AND n.at = e.at AND n.seq > e.seq AND n.actor_kind = 'system'
              AND n.text LIKE 'Review round limit reached%'
        ) THEN 'review_limit'
        WHEN e.text LIKE 'Not landed after %' THEN 'merge_limit'
        WHEN e.text = 'missing acceptance criteria' THEN 'missing_ac'
        WHEN e.text LIKE 'Base % was closed without merging%' THEN 'base_closed'
        ELSE 'unknown'
    END
    FROM activity e
    WHERE e.card = cards.key AND e.to_status = 'blocked'
    ORDER BY e.seq DESC
    LIMIT 1
), 'unknown')
WHERE status = 'blocked' AND block_cause IS NULL;

-- +goose Down
-- The backfilled causes stay: they are as true as the ones recorded since, and 00031's Down
-- drops the column with all of them.
SELECT 1;

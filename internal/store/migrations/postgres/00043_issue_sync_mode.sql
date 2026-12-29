-- +goose Up
-- github.issue_sync of the rules in force (off, linked or all), always equal to the one in rules.
ALTER TABLE repo_rules ADD COLUMN issue_sync TEXT NOT NULL DEFAULT 'linked';
-- Rules kept through a downgrade may already name a mode. They are compact JSON, matched as text so
-- that a malformed row cannot fail the migration; text inside a JSON string has its quotes escaped.
UPDATE repo_rules SET issue_sync = 'off' WHERE rules LIKE '%"issueSync":"off"%';
UPDATE repo_rules SET issue_sync = 'all' WHERE rules LIKE '%"issueSync":"all"%';

-- +goose Down
-- A version without the mode sends every linked card's events: those of a repository that is off are
-- passed over first, as when it is turned on again.
UPDATE cards SET issue_sync_error = NULL, issue_sync_attempts = 0, issue_sync_at = NULL, issue_sync_seq = COALESCE(
	(SELECT MAX(a.seq) FROM activity a WHERE a.card = cards.key AND a.seq > cards.issue_sync_seq), issue_sync_seq)
	WHERE issue_number IS NOT NULL AND repo IN (SELECT repo FROM repo_rules WHERE issue_sync = 'off');
ALTER TABLE repo_rules DROP COLUMN issue_sync;

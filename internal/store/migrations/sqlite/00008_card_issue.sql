-- +goose Up
-- The GitHub issue a card was imported from; NULL = none. One card per issue in a repository.
ALTER TABLE cards ADD COLUMN issue_number INTEGER;
ALTER TABLE cards ADD COLUMN issue_url TEXT;
CREATE UNIQUE INDEX cards_repo_issue ON cards(repo, issue_number) WHERE issue_number IS NOT NULL;

-- +goose Down
DROP INDEX cards_repo_issue;
ALTER TABLE cards DROP COLUMN issue_url;
ALTER TABLE cards DROP COLUMN issue_number;

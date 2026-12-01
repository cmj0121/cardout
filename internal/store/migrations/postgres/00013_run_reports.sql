-- +goose Up
-- A coordinator's report of one run over a repository: why it ended, its Markdown text and
-- the outcome of each card it worked (a JSON array of {key, outcome, reason}).
CREATE TABLE run_reports (
    id     BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    repo   TEXT NOT NULL REFERENCES repos(hash),
    agent  TEXT NOT NULL,
    run    TEXT NOT NULL,
    reason TEXT NOT NULL,
    text   TEXT NOT NULL DEFAULT '',
    cards  TEXT NOT NULL DEFAULT '[]',
    at     TEXT NOT NULL
);
CREATE INDEX run_reports_repo ON run_reports(repo, id);

-- +goose Down
DROP TABLE run_reports;

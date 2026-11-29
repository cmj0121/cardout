-- +goose Up
CREATE TABLE repos (
    hash    TEXT PRIMARY KEY CHECK (length(hash) = 8),
    name    TEXT NOT NULL,
    next_id INTEGER NOT NULL DEFAULT 1
);
CREATE TABLE cards (
    key        TEXT PRIMARY KEY,
    repo       TEXT NOT NULL REFERENCES repos(hash),
    id         INTEGER NOT NULL,
    type       TEXT NOT NULL CHECK (type IN ('epic','story','task','bug')),
    status     TEXT NOT NULL CHECK (status IN ('initial','planning','processing','verifying','merged','closed','blocked')),
    subject    TEXT NOT NULL,
    summary    TEXT NOT NULL DEFAULT '',
    ac         TEXT NOT NULL DEFAULT '[]', -- JSON array of strings
    parent     TEXT REFERENCES cards(key),
    rank       INTEGER NOT NULL,
    pick_at    TEXT,
    pick_agent TEXT,
    branch     TEXT,
    pr         TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE (repo, id)
);
CREATE INDEX cards_repo_rank ON cards(repo, rank);
CREATE INDEX cards_parent ON cards(parent);
CREATE TABLE activity (
    seq         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    card        TEXT NOT NULL REFERENCES cards(key),
    at          TEXT NOT NULL,
    actor_kind  TEXT NOT NULL,
    actor_name  TEXT NOT NULL,
    kind        TEXT NOT NULL,
    text        TEXT NOT NULL,
    from_status TEXT,
    to_status   TEXT
);
CREATE INDEX activity_card ON activity(card, seq);

-- +goose Down
DROP TABLE activity;
DROP TABLE cards;
DROP TABLE repos;

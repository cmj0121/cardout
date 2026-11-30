-- +goose Up
ALTER TABLE cards DROP CONSTRAINT cards_status_check,
    ADD CONSTRAINT cards_status_check CHECK (status IN ('initial','queued','planning','processing','verifying','merged','closed','blocked'));

-- +goose Down
UPDATE cards SET status = 'initial' WHERE status = 'queued';
ALTER TABLE cards DROP CONSTRAINT cards_status_check,
    ADD CONSTRAINT cards_status_check CHECK (status IN ('initial','planning','processing','verifying','merged','closed','blocked'));

-- +goose Up
-- The verified owner email a service-mode sign-in admitted the session under; '' for any other session.
ALTER TABLE sessions ADD COLUMN owner_email TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE sessions DROP COLUMN owner_email;

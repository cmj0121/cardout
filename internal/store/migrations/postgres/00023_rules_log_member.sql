-- +goose Up
-- The member whose agent token changed a repository's rules, beside the agent's name; '' for
-- anyone else (CARDOUT_TOKEN, local mode, the server's own reads).
ALTER TABLE repo_rules_log ADD COLUMN actor_member TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE repo_rules_log DROP COLUMN actor_member;

-- +goose Up
-- The plans a workspace may be on; a NULL limit is no limit. free is where every new workspace
-- starts, unlimited is the default workspace's, so an upgraded server is never over a limit.
CREATE TABLE plans (
    name        TEXT PRIMARY KEY,
    max_repos   INTEGER CHECK (max_repos >= 0),
    max_members INTEGER CHECK (max_members >= 1),
    max_cards   INTEGER CHECK (max_cards >= 0)
);
INSERT INTO plans (name, max_repos, max_members, max_cards) VALUES ('free', 3, 1, 1000);
INSERT INTO plans (name, max_repos, max_members, max_cards) VALUES ('unlimited', NULL, NULL, NULL);

-- +goose Down
DROP TABLE plans;

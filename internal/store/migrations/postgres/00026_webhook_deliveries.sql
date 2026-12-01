-- +goose Up
-- The GitHub webhook deliveries the server has taken in the last 24 hours, by X-GitHub-Delivery,
-- so a replayed delivery triggers nothing. Older rows are dropped as new ones arrive.
CREATE TABLE webhook_deliveries (
    delivery_id TEXT PRIMARY KEY,
    received_at TEXT NOT NULL
);
CREATE INDEX webhook_deliveries_received ON webhook_deliveries (received_at);

-- +goose Down
DROP TABLE webhook_deliveries;

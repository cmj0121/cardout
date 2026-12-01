-- +goose Up
-- The audit log: who changed a workspace's members, roles, grants, agent tokens, installation,
-- plan, data key, rules or repositories, what and when; a NULL workspace_id is a server-wide row
-- (a plan defined, a workspace deleted). Rows are written in the change's own transaction and
-- never change: every UPDATE and TRUNCATE is refused, and a DELETE only once its workspace is
-- gone, which is the cascade of deleting the workspace. Token values are never logged.
CREATE TABLE audit_log (
    seq          BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id BIGINT REFERENCES workspaces(id) ON DELETE CASCADE,
    at           TEXT NOT NULL,
    actor_kind   TEXT NOT NULL,
    actor        TEXT NOT NULL,
    actor_member TEXT NOT NULL DEFAULT '',
    action       TEXT NOT NULL,
    detail       TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX audit_log_workspace ON audit_log (workspace_id, seq);
-- +goose StatementBegin
CREATE FUNCTION audit_log_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        IF OLD.workspace_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM workspaces WHERE id = OLD.workspace_id) THEN
            RETURN OLD;
        END IF;
    END IF;
    RAISE EXCEPTION 'audit_log is append-only' USING ERRCODE = 'insufficient_privilege';
END
$$;
-- +goose StatementEnd
CREATE TRIGGER audit_log_append_only BEFORE UPDATE OR DELETE ON audit_log
    FOR EACH ROW EXECUTE FUNCTION audit_log_append_only();
CREATE TRIGGER audit_log_no_truncate BEFORE TRUNCATE ON audit_log
    FOR EACH STATEMENT EXECUTE FUNCTION audit_log_append_only();
-- The role CardOut connects as keeps INSERT, SELECT and the DELETE the workspace cascade needs.
REVOKE UPDATE, TRUNCATE ON audit_log FROM CURRENT_USER;
ALTER TABLE audit_log ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_log FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_scope ON audit_log
    USING (cardout_scope() IS NULL OR workspace_id = cardout_scope());

-- +goose Down
DROP TABLE audit_log;
DROP FUNCTION audit_log_append_only();

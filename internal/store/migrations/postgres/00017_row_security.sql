-- +goose Up
-- Row-level security: a transaction that sets app.workspace_id sees and writes only that
-- workspace's rows. One without it (the background jobs, the CLI, migrations) sees every row.
-- FORCE applies the policies to the tables' owner, the role CardOut connects as; a superuser or a
-- BYPASSRLS role still skips them.
-- +goose StatementBegin
CREATE FUNCTION cardout_scope() RETURNS BIGINT LANGUAGE sql STABLE AS $$
    SELECT NULLIF(current_setting('app.workspace_id', true), '')::bigint
$$;
-- +goose StatementEnd
ALTER TABLE repos ENABLE ROW LEVEL SECURITY;
ALTER TABLE repos FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_scope ON repos
    USING (cardout_scope() IS NULL OR workspace_id = cardout_scope());
ALTER TABLE cards ENABLE ROW LEVEL SECURITY;
ALTER TABLE cards FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_scope ON cards
    USING (cardout_scope() IS NULL OR repo IN (SELECT hash FROM repos WHERE workspace_id = cardout_scope()));
ALTER TABLE activity ENABLE ROW LEVEL SECURITY;
ALTER TABLE activity FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_scope ON activity
    USING (cardout_scope() IS NULL OR card IN (SELECT key FROM cards WHERE repo IN
        (SELECT hash FROM repos WHERE workspace_id = cardout_scope())));
ALTER TABLE repo_rules ENABLE ROW LEVEL SECURITY;
ALTER TABLE repo_rules FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_scope ON repo_rules
    USING (cardout_scope() IS NULL OR repo IN (SELECT hash FROM repos WHERE workspace_id = cardout_scope()));
ALTER TABLE repo_rules_log ENABLE ROW LEVEL SECURITY;
ALTER TABLE repo_rules_log FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_scope ON repo_rules_log
    USING (cardout_scope() IS NULL OR repo IN (SELECT hash FROM repos WHERE workspace_id = cardout_scope()));
ALTER TABLE run_reports ENABLE ROW LEVEL SECURITY;
ALTER TABLE run_reports FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_scope ON run_reports
    USING (cardout_scope() IS NULL OR repo IN (SELECT hash FROM repos WHERE workspace_id = cardout_scope()));

-- +goose Down
DROP POLICY workspace_scope ON run_reports;
ALTER TABLE run_reports NO FORCE ROW LEVEL SECURITY;
ALTER TABLE run_reports DISABLE ROW LEVEL SECURITY;
DROP POLICY workspace_scope ON repo_rules_log;
ALTER TABLE repo_rules_log NO FORCE ROW LEVEL SECURITY;
ALTER TABLE repo_rules_log DISABLE ROW LEVEL SECURITY;
DROP POLICY workspace_scope ON repo_rules;
ALTER TABLE repo_rules NO FORCE ROW LEVEL SECURITY;
ALTER TABLE repo_rules DISABLE ROW LEVEL SECURITY;
DROP POLICY workspace_scope ON activity;
ALTER TABLE activity NO FORCE ROW LEVEL SECURITY;
ALTER TABLE activity DISABLE ROW LEVEL SECURITY;
DROP POLICY workspace_scope ON cards;
ALTER TABLE cards NO FORCE ROW LEVEL SECURITY;
ALTER TABLE cards DISABLE ROW LEVEL SECURITY;
DROP POLICY workspace_scope ON repos;
ALTER TABLE repos NO FORCE ROW LEVEL SECURITY;
ALTER TABLE repos DISABLE ROW LEVEL SECURITY;
DROP FUNCTION cardout_scope();

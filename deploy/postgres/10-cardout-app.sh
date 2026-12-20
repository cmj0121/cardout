#!/bin/sh
# Runs once, when the postgres image sets up an empty data directory: creates cardout_app, the
# role CardOut connects as, and gives it the database. It is no superuser and has no BYPASSRLS,
# so the row-level security between workspaces binds it. psql reads the password from the
# environment itself and quotes it, so it is in no command line and no part of the SQL text.
set -eu

if [ -z "${CARDOUT_APP_DB_PASSWORD:-}" ]; then
	echo "10-cardout-app.sh: CARDOUT_APP_DB_PASSWORD is empty, so the role cardout_app was not created" >&2
	exit 1
fi

psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<'SQL'
\getenv app_password CARDOUT_APP_DB_PASSWORD
CREATE ROLE cardout_app LOGIN PASSWORD :'app_password' NOSUPERUSER NOBYPASSRLS;
ALTER DATABASE cardout OWNER TO cardout_app;
SQL

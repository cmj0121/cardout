#!/bin/bash
# End-to-end tests: runs the e2e package (build tag e2e) against a real cardout serve, once on
# SQLite and, when CARDOUT_TEST_PG_DSN names a PostgreSQL server, once more on PostgreSQL.
# E2E_DB=sqlite or E2E_DB=postgres runs only that database; postgres then needs
# CARDOUT_TEST_PG_DSN. The browser tests need Chrome or Chromium; set CARDOUT_E2E_CHROME to its
# executable when it is not in a usual place. E2E_ARGS is passed to go test, e.g.
# E2E_ARGS='-run Board -v'.
set -euo pipefail
cd "$(dirname "$0")/.."

run() {
	echo "e2e: $1"
	# shellcheck disable=SC2086
	CARDOUT_E2E_DB=$1 go test -tags e2e -count=1 ${E2E_ARGS:-} ./e2e/
}

case "${E2E_DB:-}" in
sqlite | postgres)
	run "$E2E_DB"
	;;
"")
	run sqlite
	if [ -n "${CARDOUT_TEST_PG_DSN:-}" ]; then
		run postgres
	else
		echo "e2e: skipping PostgreSQL: set CARDOUT_TEST_PG_DSN, e.g. postgres://postgres@localhost:5432/postgres?sslmode=disable"
	fi
	;;
*)
	echo "e2e: E2E_DB=$E2E_DB: want sqlite or postgres" >&2
	exit 2
	;;
esac

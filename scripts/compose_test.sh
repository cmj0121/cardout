#!/bin/bash
# Tests scripts/compose.sh against stub docker, curl and sleep, so no Docker is needed.
# The stub models the leader lock: a running color is ready only while it is the
# only running color, unless it is marked never-ready.
set -euo pipefail

src="$(cd "$(dirname "$0")" && pwd)"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

mkdir -p "$work/stub"
cat >"$work/stub/docker" <<'EOF'
#!/bin/bash
# Fake docker. State lives in $FAKE: running/<svc>, exists/<svc>,
# health-fail/<svc>, never-ready/<svc>; every call is appended to $FAKE/log.
set -u
echo "docker $* sum=${CARDOUT_CADDYFILE_SUM:-}" >>"$FAKE/log"
colors="cardout-blue cardout-green"
ready() {
	local svc=$1 other
	[ -e "$FAKE/running/$svc" ] || return 1
	[ -e "$FAKE/never-ready/$svc" ] && return 1
	for other in $colors; do
		[ "$other" != "$svc" ] && [ -e "$FAKE/running/$other" ] && return 1
	done
	return 0
}
case "$1" in
build) exit 0 ;;
update) exit 0 ;;
start)
	touch "$FAKE/running/${2#id-}"
	exit 0
	;;
compose) shift ;;
*) exit 1 ;;
esac
while [ "${1:-}" = "--profile" ]; do shift 2; done
cmd=$1
shift
case "$cmd" in
ps)
	if [ "$1" = "--status" ]; then
		ls "$FAKE/running"
	else
		[ -e "$FAKE/exists/$2" ] && echo "id-$2"
	fi
	;;
up)
	for a in "$@"; do
		case "$a" in
		-*) ;;
		*) touch "$FAKE/running/$a" "$FAKE/exists/$a" ;;
		esac
	done
	;;
stop)
	for a in "$@"; do rm -f "$FAKE/running/$a"; done
	;;
rm)
	for a in "$@"; do rm -f "$FAKE/exists/$a"; done
	;;
exec)
	svc=$2 url=${*: -1}
	[ -e "$FAKE/running/$svc" ] || exit 1
	case "$url" in
	*:8081/healthz) [ -e "$FAKE/health-fail/$svc" ] && exit 1 || echo '{"status":"ok"}' ;;
	*:8080/readyz) ready "$svc" && echo '{"status":"ready"}' || exit 1 ;;
	*) exit 1 ;;
	esac
	;;
down | run) ;;
*) exit 1 ;;
esac
EOF
cat >"$work/stub/curl" <<'EOF'
#!/bin/bash
# Fake curl: the proxy answers once any color is ready.
for svc in cardout-blue cardout-green; do
	[ -e "$FAKE/running/$svc" ] || continue
	[ -e "$FAKE/never-ready/$svc" ] && continue
	others=$(ls "$FAKE/running" | grep -c '^cardout-')
	[ "$others" -eq 1 ] && exit 0
done
exit 7
EOF
printf '#!/bin/sh\nexit 0\n' >"$work/stub/sleep"
chmod +x "$work/stub/"*

failures=0
fail() {
	echo "FAIL: $case_name: $*" >&2
	failures=$((failures + 1))
}

# setup builds a fresh repo copy and state; the arguments are running services.
setup() {
	case_name=$1
	shift
	repo="$work/repo-$case_name"
	FAKE="$work/state-$case_name"
	mkdir -p "$repo/scripts" "$repo/deploy/caddy" "$FAKE/running" "$FAKE/exists" \
		"$FAKE/health-fail" "$FAKE/never-ready"
	cp "$src/compose.sh" "$repo/scripts/compose.sh"
	echo ":8080 {}" >"$repo/deploy/caddy/Caddyfile"
	: >"$FAKE/log"
	local svc
	for svc in "$@"; do touch "$FAKE/running/$svc" "$FAKE/exists/$svc"; done
	export FAKE
}

# run_up runs compose.sh with the stubs first on PATH and a clean environment.
run_up() {
	env -i PATH="$work/stub:/usr/bin:/bin" HOME="$HOME" FAKE="$FAKE" "$@" \
		bash "$repo/scripts/compose.sh" up >"$FAKE/out" 2>&1
}

running() { [ -e "$FAKE/running/$1" ]; }
logged() { grep -q -- "$1" "$FAKE/log"; }

setup fresh
if ! run_up; then fail "exit $?: $(cat "$FAKE/out")"; fi
running cardout-blue || fail "cardout-blue is not running"
running proxy || fail "proxy is not running"
logged "up -d --no-build --remove-orphans proxy cardout-blue" || fail "fresh start keeps orphans"
logged "update --restart=unless-stopped id-cardout-blue" || fail "restart policy not set"
logged "sum=[0-9]" || fail "Caddyfile checksum not passed to compose"
grep -q "ready at http://localhost:8080$" "$FAKE/out" || fail "wrong URL: $(tail -1 "$FAKE/out")"

setup host-port
run_up CARDOUT_HOST_PORT=18080 || fail "exit $?"
grep -q "ready at http://localhost:18080$" "$FAKE/out" || fail "wrong URL: $(tail -1 "$FAKE/out")"

setup public-url
run_up CARDOUT_HOST_PORT=18080 CARDOUT_PUBLIC_URL=https://cards.example.com || fail "exit $?"
grep -q "ready at https://cards.example.com$" "$FAKE/out" || fail "wrong URL: $(tail -1 "$FAKE/out")"

setup switch proxy cardout-blue
run_up || fail "exit $?: $(cat "$FAKE/out")"
running cardout-green || fail "cardout-green is not running"
running cardout-blue && fail "cardout-blue still running"
logged "update --restart=unless-stopped id-cardout-green" || fail "restart policy not set"

setup switch-back proxy cardout-green
run_up || fail "exit $?"
running cardout-blue || fail "cardout-blue is not running"
running cardout-green && fail "cardout-green still running"

setup health-fail proxy cardout-blue
touch "$FAKE/health-fail/cardout-green"
run_up && fail "make up succeeded"
grep -q "failed its healthcheck" "$FAKE/out" || fail "no healthcheck message: $(cat "$FAKE/out")"
running cardout-blue || fail "cardout-blue was stopped"
logged "stop -t 20 cardout-blue" && fail "cardout-blue was stopped"
[ -e "$FAKE/exists/cardout-green" ] && fail "cardout-green was not removed"

setup never-ready proxy cardout-blue
touch "$FAKE/never-ready/cardout-green"
run_up && fail "make up succeeded"
grep -q "previous version was started again" "$FAKE/out" || fail "no ready message: $(cat "$FAKE/out")"
running cardout-blue || fail "cardout-blue was not started again"
logged "start id-cardout-blue" || fail "cardout-blue was not started again"
[ -e "$FAKE/exists/cardout-green" ] && fail "cardout-green was not removed"

setup down proxy cardout-blue
env -i PATH="$work/stub:/usr/bin:/bin" FAKE="$FAKE" bash "$repo/scripts/compose.sh" down >/dev/null 2>&1 ||
	fail "exit $?"
logged "compose --profile green --profile pg down --remove-orphans" || fail "down keeps orphans"

if [ "$failures" -ne 0 ]; then
	echo "compose_test: $failures failure(s)" >&2
	exit 1
fi
echo "compose_test: ok"

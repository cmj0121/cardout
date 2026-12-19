#!/bin/bash
# Tests deploy/compose.sh and deploy/backup.sh against stub docker, curl and sleep, so no Docker is needed.
# The stub models the leader lock: a running color is ready only while it is the
# only running color, unless it is marked never-ready or its binary expects another schema.
set -euo pipefail
# The directories the cases make must not be group-writable: make up refuses such a one.
umask 022

src="$(cd "$(dirname "$0")" && pwd)"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

mkdir -p "$work/stub"
cat >"$work/stub/docker" <<'EOF'
#!/bin/bash
# Fake docker. State lives in $FAKE: running/<svc>, exists/<svc>,
# health-fail/<svc>, never-ready/<svc>, interrupt-ready/<svc>, interrupt-stop/<svc>, interrupt-run,
# interrupt-export, start-fail, stop-fail, snapshot-fail, dump-fail, dump-empty, rmi-fail, tag-fail,
# image-missing, pg-unready; volume-snapshot holds the newest snapshot in the data volume; ncpu
# holds the host's CPU count, and without it docker info fails; every call is appended to
# $FAKE/log.
# The schema: schema holds its version, migrates/<svc> the version <svc> migrates it to when it
# starts, binary/<svc> the only version <svc> is ready on; version-fail and down-fail fail
# migrate version and migrate down-to, and version-fail-after holds how many migrate version
# calls succeed before the rest fail.
# PostgreSQL: dump-bad and dump-cut fail listing and reading an archive, dump-foreign lists another
# application's; objects holds how many objects the database has (none without it), objects-fail
# fails counting them, restore-fail and interrupt-restore stop pg_restore, and restored holds
# what it read. role-missing is a server without the role, aside names the database set aside,
# aside-objects holds its objects, and no-db says there is no database cardout. plant names a path
# that becomes a symlink to the directory elsewhere during a dump, and probe-lock has a dump note
# in lock-held whether the checkout is locked. docker-root holds the directory docker info names.
set -u
echo "docker $* sum=${CARDOUT_CADDYFILE_SUM:-}" >>"$FAKE/log"
# interrupt sends TERM to compose.sh, past the command substitution that may run docker.
interrupt() {
	local target=$PPID parent
	parent=$(ps -o ppid= -p "$PPID" | tr -d ' ')
	case "$(ps -o args= -p "$parent")" in
	*deploy/compose.sh*) target=$parent ;;
	esac
	kill -TERM "$target"
}
colors="cardout-blue cardout-green"
ready() {
	local svc=$1 other
	[ -e "$FAKE/running/$svc" ] || return 1
	[ -e "$FAKE/never-ready/$svc" ] && return 1
	[ -e "$FAKE/binary/$svc" ] && [ "$(cat "$FAKE/binary/$svc")" != "$(cat "$FAKE/schema")" ] && return 1
	for other in $colors; do
		[ "$other" != "$svc" ] && [ -e "$FAKE/running/$other" ] && return 1
	done
	return 0
}
case "$1" in
build) exit 0 ;;
update) exit 0 ;;
info)
	if [ "$3" = '{{.DockerRootDir}}' ]; then
		[ -e "$FAKE/docker-root" ] || exit 1
		cat "$FAKE/docker-root"
		exit 0
	fi
	[ -e "$FAKE/ncpu" ] || exit 1
	cat "$FAKE/ncpu"
	exit 0
	;;
rmi)
	[ -e "$FAKE/rmi-fail" ] && exit 1
	exit 0
	;;
tag)
	[ -e "$FAKE/tag-fail" ] && exit 1
	exit 0
	;;
image)
	[ -e "$FAKE/image-missing" ] && exit 1
	exit 0
	;;
start)
	[ -e "$FAKE/start-fail" ] && exit 1
	touch "$FAKE/running/${2#id-}"
	exit 0
	;;
compose) shift ;;
*) exit 1 ;;
esac
while :; do
	case "${1:-}" in
	--profile | --project-directory | -f) shift 2 ;;
	*) break ;;
	esac
done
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
		*)
			touch "$FAKE/running/$a" "$FAKE/exists/$a"
			if [ -e "$FAKE/migrates/$a" ]; then cp "$FAKE/migrates/$a" "$FAKE/schema"; fi
			;;
		esac
	done
	;;
stop)
	[ -e "$FAKE/stop-fail" ] && exit 1
	for a in "$@"; do
		rm -f "$FAKE/running/$a"
		if [ -e "$FAKE/interrupt-stop/$a" ]; then interrupt; fi
	done
	;;
rm)
	for a in "$@"; do rm -f "$FAKE/exists/$a"; done
	;;
exec)
	svc=$2 url=${*: -1}
	[ -e "$FAKE/running/$svc" ] || exit 1
	case "$url" in
	*:8081/healthz) [ -e "$FAKE/health-fail/$svc" ] && exit 1 || echo '{"status":"ok"}' ;;
	*:8080/readyz)
		[ -e "$FAKE/interrupt-ready/$svc" ] && interrupt && exit 1
		ready "$svc" && echo '{"status":"ready"}' || exit 1
		;;
	*)
		case "$*" in
		*"cardout export"*)
			[ -e "$FAKE/interrupt-export" ] && interrupt && exit 1
			echo '{"cards":[]}'
			;;
		*"cardout backup --file -"*) printf 'SQLite format 3' ;;
		*"pg_isready "*) [ -e "$FAKE/pg-unready" ] && exit 1 || exit 0 ;;
		*"pg_dump "*)
			[ -e "$FAKE/dump-fail" ] && exit 1
			[ -e "$FAKE/dump-empty" ] && exit 0
			[ -e "$FAKE/plant" ] && ln -s "$FAKE/elsewhere" "$(cat "$FAKE/plant")"
			if [ -e "$FAKE/probe-lock" ]; then
				exec 8<"$(cat "$FAKE/probe-lock")"
				perl -MFcntl=:flock -e 'open(my $f, "<&=", 8) or die; exit(flock($f, LOCK_EX | LOCK_NB) ? 0 : 1)' || touch "$FAKE/lock-held"
			fi
			printf 'PGDMP'
			;;
		*"pg_restore --list")
			cat >/dev/null
			[ -e "$FAKE/dump-bad" ] && exit 1
			[ -e "$FAKE/dump-foreign" ] && echo "1; 0 1 TABLE DATA public other cardout" && exit 0
			echo "1; 0 1 TABLE DATA public goose_db_version cardout"
			;;
		*"pg_restore -f /dev/null")
			cat >/dev/null
			[ -e "$FAKE/dump-cut" ] && exit 1 || exit 0
			;;
		*"pg_restore "*)
			cat >"$FAKE/restored"
			[ -e "$FAKE/interrupt-restore" ] && interrupt && exit 1
			[ -e "$FAKE/restore-fail" ] && exit 1 || exit 0
			;;
		# like docker compose exec, these take whatever input they are left
		*"ALTER DATABASE cardout RENAME TO "*)
			cat >/dev/null
			[ ! -e "$FAKE/no-db" ] || exit 1
			[[ $* =~ cardout_aside_[0-9_]* ]] && echo "${BASH_REMATCH[0]}" >"$FAKE/aside"
			[ ! -e "$FAKE/objects" ] || mv "$FAKE/objects" "$FAKE/aside-objects"
			touch "$FAKE/no-db"
			;;
		*"createdb "*)
			cat >/dev/null
			rm "$FAKE/no-db"
			;;
		*"dropdb "*)
			cat >/dev/null
			[ ! -e "$FAKE/no-db" ] && touch "$FAKE/no-db"
			;;
		*"psql -X -U cardout -d postgres "*)
			sql=$(cat)
			case "$sql" in
			*pg_roles*) [ -e "$FAKE/role-missing" ] && echo 0 || echo 1 ;;
			*"LIMIT 1"*) cat "$FAKE/aside" 2>/dev/null || true ;;
			*"IN ('cardout', :'aside')"*)
				[ -e "$FAKE/no-db" ] || echo cardout
				cat "$FAKE/aside" 2>/dev/null || true
				;;
			'ALTER DATABASE :"aside" RENAME TO cardout')
				[ -e "$FAKE/no-db" ] && rm "$FAKE/no-db" "$FAKE/aside" || exit 1
				[ ! -e "$FAKE/aside-objects" ] || mv "$FAKE/aside-objects" "$FAKE/objects"
				;;
			*) exit 1 ;;
			esac
			;;
		*"psql -X -U "*" -d dbname=cardout options=-csearch_path=pg_catalog "*)
			cat >/dev/null
			[ -e "$FAKE/objects-fail" ] || [ -e "$FAKE/no-db" ] && exit 1
			cat "$FAKE/objects" 2>/dev/null || echo 0
			;;
		*) exit 1 ;;
		esac
		;;
	esac
	;;
run)
	[ -e "$FAKE/interrupt-run" ] && interrupt
	case "$*" in
	*" snapshot "*) [ -e "$FAKE/snapshot-fail" ] && exit 1 ;;
	*" migrate version"*)
		[ -e "$FAKE/version-fail" ] && exit 1
		[ -e "$FAKE/version-fail-after" ] &&
			[ "$(grep -c ' migrate version' "$FAKE/log")" -gt "$(cat "$FAKE/version-fail-after")" ] && exit 1
		cat "$FAKE/schema"
		;;
	*" migrate down-to "*)
		[ -e "$FAKE/down-fail" ] && exit 1
		echo "${*: -1}" >"$FAKE/schema"
		;;
	*" backup --file -"*) printf 'SQLite format 3' ;;
	*"ls /data/snapshots/"*) [ -e "$FAKE/volume-snapshot" ] && cat "$FAKE/volume-snapshot" ;;
	esac
	exit 0
	;;
down) ;;
*) exit 1 ;;
esac
EOF
cat >"$work/stub/curl" <<'EOF'
#!/bin/bash
# Fake curl: the proxy answers once any color is ready. An alert, the one call that reads its
# config from stdin, is kept in alert-args and alert-config and counted in alert-tries; it fails
# when alert-fail exists, as often as the number in it or always.
case "$*" in
*"--config -"*)
	printf '%s\n' "$@" >"$FAKE/alert-args"
	cat >"$FAKE/alert-config"
	echo try >>"$FAKE/alert-tries"
	[ -e "$FAKE/alert-fail" ] || exit 0
	times=$(cat "$FAKE/alert-fail")
	[ -n "$times" ] && [ "$(wc -l <"$FAKE/alert-tries")" -gt "$times" ] && exit 0 || exit 22
	;;
esac
echo "curl ${*: -1}" >>"$FAKE/log"
for svc in cardout-blue cardout-green; do
	[ -e "$FAKE/running/$svc" ] || continue
	[ -e "$FAKE/never-ready/$svc" ] && continue
	others=$(ls "$FAKE/running" | grep -c '^cardout-')
	[ "$others" -eq 1 ] && exit 0
done
exit 7
EOF
cat >"$work/stub/git" <<'EOF'
#!/bin/bash
# Fake git: the commit is $FAKE/commit, the tree is dirty when $FAKE/dirty exists, and
# $FAKE/no-git stands for a checkout git cannot read.
[ -e "$FAKE/no-git" ] && exit 128
dirty=""
[ -e "$FAKE/dirty" ] && dirty=-dirty
case "$*" in
"describe --tags --always --dirty") echo "v1.2.3-4-g$(cat "$FAKE/commit")$dirty" ;;
"rev-parse --short HEAD") cat "$FAKE/commit" ;;
"diff --quiet HEAD --") [ -z "$dirty" ] ;;
*) exit 1 ;;
esac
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
	mkdir -p "$repo/deploy" "$repo/deploy/caddy" "$FAKE/running" "$FAKE/exists" \
		"$FAKE/health-fail" "$FAKE/never-ready" "$FAKE/interrupt-ready" "$FAKE/interrupt-stop" \
		"$FAKE/migrates" "$FAKE/binary"
	echo 5 >"$FAKE/schema"
	echo abc1234 >"$FAKE/commit"
	cp "$src/compose.sh" "$src/backup.sh" "$src/lib.sh" "$repo/deploy/"
	echo ":8080 {}" >"$repo/deploy/caddy/Caddyfile"
	: >"$FAKE/log"
	local svc
	for svc in "$@"; do touch "$FAKE/running/$svc" "$FAKE/exists/$svc"; done
	export FAKE
}

# run_up runs compose.sh with the stubs first on PATH and a clean environment.
run_up() {
	env -i PATH="$work/stub:/usr/bin:/bin" HOME="$HOME" FAKE="$FAKE" "$@" \
		bash "$repo/deploy/compose.sh" up >"$FAKE/out" 2>&1
}

# run_cmd runs another compose.sh command the same way.
run_cmd() {
	env -i PATH="$work/stub:/usr/bin:/bin" HOME="$HOME" FAKE="$FAKE" \
		bash "$repo/deploy/compose.sh" "$@" >"$FAKE/out" 2>&1
}

# run_env runs a command with the stubs and the settings given before it: run_env A=b bash ...
run_env() {
	env -i PATH="$work/stub:/usr/bin:/bin" HOME="$HOME" FAKE="$FAKE" "$@" >"$FAKE/out" 2>&1
}

# run_printed runs the indented commands the last run printed, pasted as one block into a shell
# in the repository root; put-back, which undoes the others, only when $1 is put-back.
run_printed() {
	local commands
	commands=$(sed -n 's/^  //p' "$FAKE/out" | grep -v "compose.sh put-back " || true)
	[ "${1:-}" != put-back ] || commands=$(sed -n 's/^  //p' "$FAKE/out" | grep "compose.sh put-back ")
	cp "$src/Makefile" "$repo/deploy/Makefile"
	cp "$src/../Makefile" "$repo/Makefile"
	: >"$FAKE/log"
	(cd "$repo" && run_env "${pg_env[@]}" bash -s <<<"$commands")
}

running() { [ -e "$FAKE/running/$1" ]; }
logged() { grep -q -- "$1" "$FAKE/log"; }
# before passes when the first log line matching $1 comes before the first matching $2.
before() {
	local a b
	a=$(grep -n -- "$1" "$FAKE/log" | head -n 1 | cut -d: -f1)
	b=$(grep -n -- "$2" "$FAKE/log" | head -n 1 | cut -d: -f1)
	[ -n "$a" ] && [ -n "$b" ] && [ "$a" -lt "$b" ]
}
ready_probe="exec -T cardout-green wget -qO- http://127.0.0.1:8080/readyz"
snapshot_call="run --rm --no-deps --pull never -T cardout-blue snapshot --dir /data/snapshots --keep"

setup fresh
run_up || fail "exit $?: $(cat "$FAKE/out")"
running cardout-blue || fail "cardout-blue is not running"
running proxy || fail "proxy is not running"
logged "up -d --no-build --remove-orphans proxy cardout-blue" || fail "fresh start keeps orphans"
logged "update --restart=unless-stopped id-cardout-blue" || fail "restart policy not set"
logged "sum=[0-9]" || fail "Caddyfile checksum not passed to compose"
grep -q "ready at http://localhost:8080$" "$FAKE/out" || fail "wrong URL: $(tail -1 "$FAKE/out")"

setup snapshot-fresh
run_up || fail "exit $?: $(cat "$FAKE/out")"
before "$snapshot_call 5" "up -d --no-build --remove-orphans proxy cardout-blue" ||
	fail "no snapshot before the first start: $(cat "$FAKE/log")"

setup snapshot-switch proxy cardout-blue
run_up || fail "exit $?: $(cat "$FAKE/out")"
before "$snapshot_call 5" "force-recreate cardout-green" ||
	fail "no snapshot before the new color starts: $(cat "$FAKE/log")"

setup snapshot-keep proxy cardout-blue
run_up CARDOUT_SNAPSHOT_KEEP=3 || fail "exit $?: $(cat "$FAKE/out")"
logged "$snapshot_call 3" || fail "CARDOUT_SNAPSHOT_KEEP not passed: $(cat "$FAKE/log")"

setup snapshot-fail proxy cardout-blue
touch "$FAKE/snapshot-fail"
run_up && fail "make up succeeded without a snapshot"
grep -q "could not snapshot the database" "$FAKE/out" || fail "no snapshot message: $(cat "$FAKE/out")"
running cardout-blue || fail "cardout-blue was stopped"
[ -e "$FAKE/exists/cardout-green" ] && fail "cardout-green was started"

setup snapshot-pg
run_up CARDOUT_DB_DRIVER=postgres POSTGRES_PASSWORD=s3cret-pass || fail "exit $?: $(cat "$FAKE/out")"
logged " snapshot " && fail "snapshot taken on postgres"

# PostgreSQL in the compose stack: an upgrade dumps it to the host before the new color starts.
pg_env=(CARDOUT_DB_DRIVER=postgres POSTGRES_PASSWORD=s3cret-pass CARDOUT_APP_DB_PASSWORD=app-pass
	"CARDOUT_DB_DSN=postgres://cardout:s3cret-pass@postgres:5432/cardout?sslmode=disable")
dump_call="exec -T postgres pg_dump -U cardout -d cardout -Fc"
dump_name='cardout-[0-9]{8}T[0-9]{6}Z-schema5\.dump'
mode() { ls -ld "$1" | cut -c1-10; }

setup dump-switch postgres proxy cardout-blue
echo 6 >"$FAKE/migrates/cardout-green"
run_up "${pg_env[@]}" || fail "exit $?: $(cat "$FAKE/out")"
before "$dump_call" "force-recreate cardout-green" || fail "no dump before the new color migrates: $(cat "$FAKE/log")"
logged " snapshot " && fail "SQLite snapshot taken on postgres"
dumps="$repo/cardout-data/snapshots"
[ "$(ls -A "$dumps" | grep -cE "^$dump_name\$")" = 1 ] && [ "$(ls -A "$dumps" | wc -l)" -eq 1 ] ||
	fail "want one dump named for schema 5, got: $(ls -A "$dumps")"
[ "$(cat "$dumps"/*.dump)" = "PGDMP" ] || fail "dump content: $(cat "$dumps"/*.dump)"
[ "$(mode "$(echo "$dumps"/*.dump)")" = "-rw-------" ] || fail "dump mode: $(mode "$(echo "$dumps"/*.dump)")"
[ "$(mode "$dumps")" = "drwx------" ] || fail "snapshot directory mode: $(mode "$dumps")"

setup dump-keep postgres proxy cardout-blue
mkdir -p "$FAKE/snaps"
for day in 01 02 03 04 05; do echo old >"$FAKE/snaps/cardout-202601${day}T000000Z-schema4.dump"; done
echo mine >"$FAKE/snaps/notes.txt"
run_up "${pg_env[@]}" CARDOUT_SNAPSHOT_DIR="$FAKE/snaps" CARDOUT_SNAPSHOT_KEEP=3 || fail "exit $?: $(cat "$FAKE/out")"
got=$(ls "$FAKE/snaps" | sed -E "s/^$dump_name\$/new/" | tr '\n' ' ')
[ "$got" = "cardout-20260104T000000Z-schema4.dump cardout-20260105T000000Z-schema4.dump new notes.txt " ] ||
	fail "want the newest 3 dumps and the other file kept, got: $got"

setup dump-keep-default postgres proxy cardout-blue
mkdir -p "$FAKE/snaps"
for day in 01 02 03 04 05 06; do echo old >"$FAKE/snaps/cardout-202601${day}T000000Z-schema4.dump"; done
run_up "${pg_env[@]}" CARDOUT_SNAPSHOT_DIR="$FAKE/snaps" || fail "exit $?: $(cat "$FAKE/out")"
[ "$(ls "$FAKE/snaps" | wc -l)" -eq 5 ] || fail "want 5 dumps kept by default, got: $(ls "$FAKE/snaps")"
[ -e "$FAKE/snaps/cardout-20260102T000000Z-schema4.dump" ] && fail "an old dump was not pruned"

# A keep that is not a number of 1 or more stops before the dump: 00 would prune every dump.
for keep in many 0 00; do
	setup "dump-keep-invalid-$keep" postgres proxy cardout-blue
	mkdir -p "$FAKE/snaps"
	echo old >"$FAKE/snaps/cardout-20260101T000000Z-schema4.dump"
	run_up "${pg_env[@]}" CARDOUT_SNAPSHOT_DIR="$FAKE/snaps" CARDOUT_SNAPSHOT_KEEP="$keep" &&
		fail "make up accepted CARDOUT_SNAPSHOT_KEEP=$keep"
	grep -q "CARDOUT_SNAPSHOT_KEEP must be a whole number" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
	logged "pg_dump" && fail "dumped on an invalid keep"
	[ "$(ls -A "$FAKE/snaps")" = "cardout-20260101T000000Z-schema4.dump" ] || fail "dumps changed: $(ls -A "$FAKE/snaps")"
	[ -e "$FAKE/exists/cardout-green" ] && fail "cardout-green was started"
done

setup dump-keep-leading-zero postgres proxy cardout-blue
mkdir -p "$FAKE/snaps"
for day in 01 02 03; do echo old >"$FAKE/snaps/cardout-202601${day}T000000Z-schema4.dump"; done
run_up "${pg_env[@]}" CARDOUT_SNAPSHOT_DIR="$FAKE/snaps" CARDOUT_SNAPSHOT_KEEP=02 || fail "exit $?: $(cat "$FAKE/out")"
got=$(ls "$FAKE/snaps" | sed -E "s/^$dump_name\$/new/" | tr '\n' ' ')
[ "$got" = "cardout-20260103T000000Z-schema4.dump new " ] || fail "want the newest 2 dumps, got: $got"

setup dump-empty postgres proxy cardout-blue
touch "$FAKE/dump-empty"
run_up "${pg_env[@]}" && fail "make up accepted an empty dump"
grep -q "could not dump the database; the running version was left in place" "$FAKE/out" ||
	fail "no dump message: $(cat "$FAKE/out")"
running cardout-blue || fail "cardout-blue was stopped"
[ -e "$FAKE/exists/cardout-green" ] && fail "cardout-green was started"
[ -z "$(ls -A "$repo/cardout-data/snapshots")" ] || fail "an empty dump left: $(ls -A "$repo/cardout-data/snapshots")"

setup dump-foreign postgres proxy cardout-blue
mkdir -p "$FAKE/snaps"
echo old >"$FAKE/snaps/cardout-20260101T000000Z-schema4.dump"
touch "$FAKE/dump-foreign"
run_up "${pg_env[@]}" CARDOUT_SNAPSHOT_DIR="$FAKE/snaps" CARDOUT_SNAPSHOT_KEEP=1 && fail "make up accepted a dump it could not restore"
[ "$(ls -A "$FAKE/snaps")" = "cardout-20260101T000000Z-schema4.dump" ] || fail "dumps changed: $(ls -A "$FAKE/snaps")"
[ -e "$FAKE/exists/cardout-green" ] && fail "cardout-green was started"

setup dump-fail postgres proxy cardout-blue
touch "$FAKE/dump-fail"
run_up "${pg_env[@]}" && fail "make up succeeded without a dump"
grep -q "could not dump the database; the running version was left in place" "$FAKE/out" ||
	fail "no dump message: $(cat "$FAKE/out")"
running cardout-blue || fail "cardout-blue was stopped"
[ -e "$FAKE/exists/cardout-green" ] && fail "cardout-green was started"
logged "stop" && fail "something was stopped: $(cat "$FAKE/log")"
logged " up -d" && fail "something was started: $(cat "$FAKE/log")"
[ -z "$(ls -A "$repo/cardout-data/snapshots")" ] || fail "a failed dump left: $(ls -A "$repo/cardout-data/snapshots")"
[ -e "$repo/cardout-data/deploy/rollback" ] && fail "a rollback record was written"

# With no color running PostgreSQL is started alone and asked for its schema version: only a
# database without a schema, a first start, has nothing to dump.
pg_alone="up -d --no-build postgres "
pg_probe="exec -T postgres pg_isready -q -h 127.0.0.1 -U cardout -d cardout"
fresh_call="up -d --no-build --remove-orphans postgres proxy cardout-blue"

setup dump-first-start
echo 0 >"$FAKE/schema"
echo 5 >"$FAKE/migrates/cardout-blue"
run_up "${pg_env[@]}" || fail "exit $?: $(cat "$FAKE/out")"
before "$pg_alone" "$pg_probe" || fail "postgres not started and awaited first: $(cat "$FAKE/log")"
before "$pg_probe" " migrate version" || fail "schema read before postgres was ready: $(cat "$FAKE/log")"
logged "pg_dump" && fail "dumped on a first start"
grep -q "external database" "$FAKE/out" && fail "first start warned: $(cat "$FAKE/out")"
running postgres || fail "postgres is not running"
running cardout-blue || fail "cardout-blue is not running"
[ -e "$repo/cardout-data/snapshots" ] && fail "a first start created the snapshot directory"

# After make down, a crash or a stop, the database exists: it is dumped before blue migrates it.
for was in down stopped; do
	if [ "$was" = down ]; then setup dump-after-down; else setup dump-after-stopped postgres proxy; fi
	echo 6 >"$FAKE/migrates/cardout-blue"
	run_up "${pg_env[@]}" || fail "exit $?: $(cat "$FAKE/out")"
	before "$pg_alone" "$pg_probe" || fail "postgres not started and awaited first: $(cat "$FAKE/log")"
	before "$dump_call" "$fresh_call" || fail "no dump before blue migrates: $(cat "$FAKE/log")"
	dumps="$repo/cardout-data/snapshots"
	[ "$(ls -A "$dumps" | grep -cE "^$dump_name\$")" = 1 ] && [ "$(ls -A "$dumps" | wc -l)" -eq 1 ] ||
		fail "want one dump named for schema 5, got: $(ls -A "$dumps")"
	running cardout-blue || fail "cardout-blue is not running"
done

setup dump-after-down-fails
touch "$FAKE/dump-fail"
run_up "${pg_env[@]}" && fail "make up succeeded without a dump"
grep -qx "make up: could not dump the database; CardOut was not started" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
logged "$fresh_call" && fail "something that migrates was started: $(cat "$FAKE/log")"
[ -e "$FAKE/exists/cardout-blue" ] && fail "cardout-blue was started"

setup dump-after-down-version-fails
touch "$FAKE/version-fail"
run_up "${pg_env[@]}" && fail "make up succeeded without the schema version"
grep -qx "make up: could not read the schema version; CardOut was not started" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
logged "pg_dump" && fail "dumped without a schema version"
[ -e "$FAKE/exists/cardout-blue" ] && fail "cardout-blue was started"

setup dump-after-down-pg-unready
touch "$FAKE/pg-unready"
run_up "${pg_env[@]}" CARDOUT_READY_WAIT=2 && fail "make up succeeded without PostgreSQL"
grep -qx "make up: PostgreSQL did not become ready; CardOut was not started" "$FAKE/out" ||
	fail "no message: $(cat "$FAKE/out")"
[ "$(grep -c "$pg_probe" "$FAKE/log")" = 4 ] || fail "want 4 probes in 2 s, got $(grep -c "$pg_probe" "$FAKE/log")"
logged " migrate version" && fail "schema read from a database that is not ready"
[ -e "$FAKE/exists/cardout-blue" ] && fail "cardout-blue was started"

setup dump-external-first-start
run_up CARDOUT_DB_DRIVER=postgres POSTGRES_PASSWORD=s3cret-pass \
	"CARDOUT_DB_DSN=postgres://cardout:pw@db.example.com:5432/cardout" || fail "exit $?: $(cat "$FAKE/out")"
logged "$pg_alone" && fail "the compose postgres was started alone for an external database"
logged "pg_dump" && fail "dumped an external database"
grep -q "external database" "$FAKE/out" && fail "first start warned: $(cat "$FAKE/out")"

# A snapshot directory its group or others may write to is not used: they could plant dumps
# that push the real ones out. make up stops before the dump and leaves the running version.
for bits in 770 707; do
	setup "dump-dir-writable-$bits" postgres proxy cardout-blue
	mkdir -p "$FAKE/snaps"
	echo old >"$FAKE/snaps/cardout-20260101T000000Z-schema4.dump"
	chmod "$bits" "$FAKE/snaps"
	run_up "${pg_env[@]}" CARDOUT_SNAPSHOT_DIR="$FAKE/snaps" && fail "make up dumped into a directory others write to"
	grep -qxF "make up: $FAKE/snaps is writable by other users, so no dump was taken and the running version was left in place; chmod 700 $FAKE/snaps" "$FAKE/out" ||
		fail "no message: $(cat "$FAKE/out")"
	logged "pg_dump" && fail "dumped"
	logged "stop\| up -d" && fail "something was stopped or started: $(cat "$FAKE/log")"
	running cardout-blue || fail "cardout-blue was stopped"
	[ "$(ls -A "$FAKE/snaps")" = "cardout-20260101T000000Z-schema4.dump" ] || fail "dumps changed: $(ls -A "$FAKE/snaps")"
done

setup dump-external proxy cardout-blue
run_up CARDOUT_DB_DRIVER=postgres POSTGRES_PASSWORD=s3cret-pass \
	"CARDOUT_DB_DSN=postgres://cardout:p%40ss@db.example.com:5432/cardout" || fail "exit $?: $(cat "$FAKE/out")"
grep -qx "make up: warning: no pre-upgrade dump is taken for an external database" "$FAKE/out" ||
	fail "no external database warning: $(cat "$FAKE/out")"
logged "pg_dump" && fail "dumped an external database"
running cardout-green || fail "the upgrade did not continue"

# The compose database stays the compose database with an @ in the query or a quoted host.
dsn_case=0
for dsn in "postgres://cardout:pw@postgres:5432/cardout?application_name=a@b" \
	"host='postgres' user=cardout dbname=cardout" 'host="postgres" user=cardout'; do
	dsn_case=$((dsn_case + 1))
	setup "dump-dsn-$dsn_case" postgres proxy cardout-blue
	run_up CARDOUT_DB_DRIVER=postgres POSTGRES_PASSWORD=s3cret-pass CARDOUT_APP_DB_PASSWORD=app-pass \
		"CARDOUT_DB_DSN=$dsn" || fail "exit $?: $(cat "$FAKE/out")"
	logged "$dump_call" || fail "no dump for $dsn: $(cat "$FAKE/out")"
done

setup dump-external-keyword proxy cardout-blue
run_up CARDOUT_DB_DRIVER=postgres POSTGRES_PASSWORD=s3cret-pass \
	"CARDOUT_DB_DSN=host='db.example.com' user=cardout" || fail "exit $?: $(cat "$FAKE/out")"
grep -q "no pre-upgrade dump is taken for an external database" "$FAKE/out" || fail "no warning: $(cat "$FAKE/out")"
logged "pg_dump" && fail "dumped an external database"

setup dump-keyword-dsn postgres proxy cardout-blue
run_up CARDOUT_DB_DRIVER=postgres POSTGRES_PASSWORD=s3cret-pass CARDOUT_APP_DB_PASSWORD=app-pass \
	"CARDOUT_DB_DSN=host=postgres user=cardout password=s3cret-pass dbname=cardout" || fail "exit $?: $(cat "$FAKE/out")"
logged "$dump_call" || fail "no dump for a keyword DSN on the compose database: $(cat "$FAKE/out")"

# The build carries its version and commit and is tagged by commit beside cardout:local.
setup build-tags
run_up || fail "exit $?: $(cat "$FAKE/out")"
logged "docker build --build-arg VERSION=v1.2.3-4-gabc1234 --build-arg COMMIT=abc1234 -t cardout:local -t cardout:abc1234 -f deploy/Dockerfile \. " ||
	fail "build not versioned: $(grep 'docker build' "$FAKE/log")"

setup build-dirty
touch "$FAKE/dirty"
run_up || fail "exit $?: $(cat "$FAKE/out")"
logged "build --build-arg VERSION=v1.2.3-4-gabc1234-dirty --build-arg COMMIT=abc1234-dirty -t cardout:local -t cardout:abc1234-dirty " ||
	fail "dirty build not marked: $(grep 'docker build' "$FAKE/log")"

setup build-no-git
touch "$FAKE/no-git"
run_up || fail "exit $?: $(cat "$FAKE/out")"
logged "build --build-arg VERSION=dev --build-arg COMMIT=dev -t cardout:local -t cardout:dev " ||
	fail "build without git: $(grep 'docker build' "$FAKE/log")"

# The rollback record names the serving image and the one it replaced; a rebuild of the same
# commit keeps the previous pair, and only the current and previous images keep their tag.
record_is() {
	local got
	got=$(grep -v '^written=' "$record" | tr '\n' ' ')
	[ "$got" = "$1 " ] || fail "record is: $got"
}

setup record
record="$repo/cardout-data/deploy/rollback"
run_up || fail "exit $?: $(cat "$FAKE/out")"
record_is "current_image=cardout:abc1234 current_schema=5 previous_image= previous_schema="
grep -qE '^written=[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$' "$record" || fail "no UTC time: $(cat "$record")"
[ "$(mode "$record")" = "-rw-------" ] || fail "record mode: $(mode "$record")"
[ "$(ls -A "$repo/cardout-data/deploy")" = "rollback" ] || fail "state directory holds: $(ls -A "$repo/cardout-data/deploy")"
echo bbb2222 >"$FAKE/commit"
echo 6 >"$FAKE/migrates/cardout-green"
run_up || fail "second: exit $?: $(cat "$FAKE/out")"
record_is "current_image=cardout:bbb2222 current_schema=6 previous_image=cardout:abc1234 previous_schema=5"
logged "docker rmi" && fail "the previous image lost its tag: $(grep rmi "$FAKE/log")"
touch "$FAKE/dirty"
run_up || fail "dirty: exit $?: $(cat "$FAKE/out")"
record_is "current_image=cardout:bbb2222-dirty current_schema=6 previous_image=cardout:bbb2222 previous_schema=6"
logged "docker rmi -- cardout:abc1234 " || fail "the image before the previous one kept its tag"
echo 7 >"$FAKE/migrates/cardout-green"
run_up || fail "dirty again: exit $?: $(cat "$FAKE/out")"
record_is "current_image=cardout:bbb2222-dirty current_schema=7 previous_image=cardout:bbb2222 previous_schema=6"
[ "$(grep -c 'docker rmi' "$FAKE/log")" = 1 ] || fail "a rebuild of the same tag removed an image: $(grep rmi "$FAKE/log")"

# Going back to the previous commit swaps the pair and removes neither image; a failing
# docker rmi does not fail make up.
setup record-swap proxy cardout-blue
record="$FAKE/state/rollback"
touch "$FAKE/rmi-fail"
for commit in aaa1111 bbb2222 aaa1111; do
	echo "$commit" >"$FAKE/commit"
	run_up CARDOUT_STATE_DIR="$FAKE/state" || fail "$commit: exit $?: $(cat "$FAKE/out")"
done
record_is "current_image=cardout:aaa1111 current_schema=5 previous_image=cardout:bbb2222 previous_schema=5"
logged "docker rmi" && fail "an image still in the record lost its tag: $(grep rmi "$FAKE/log")"
echo ccc3333 >"$FAKE/commit"
run_up CARDOUT_STATE_DIR="$FAKE/state" || fail "a failing docker rmi failed make up: $(cat "$FAKE/out")"
logged "docker rmi -- cardout:bbb2222 " || fail "the oldest image kept its tag"

# Once the new version serves, a record that cannot be written is a warning, not a failure,
# and the record of the version before is not left to mislead make rollback.
setup record-version-fails proxy cardout-blue
record="$repo/cardout-data/deploy/rollback"
mkdir -p "$repo/cardout-data/deploy"
echo "current_image=cardout:old0000" >"$record"
echo 1 >"$FAKE/version-fail-after"
run_up || fail "exit $?: $(cat "$FAKE/out")"
running cardout-green || fail "the switch did not happen"
grep -q "warning: could not read the schema version, so no rollback record was written" "$FAKE/out" ||
	fail "no warning: $(cat "$FAKE/out")"
[ -e "$record" ] && fail "a stale rollback record was kept"
grep -q "CardOut is ready at" "$FAKE/out" || fail "not reported ready: $(cat "$FAKE/out")"

setup record-state-dir-fails proxy cardout-blue
echo file >"$FAKE/not-a-dir"
run_up CARDOUT_STATE_DIR="$FAKE/not-a-dir/state" || fail "exit $?: $(cat "$FAKE/out")"
running cardout-green || fail "the switch did not happen"
grep -q "warning: could not create the state directory, so no rollback record was written" "$FAKE/out" ||
	fail "no warning: $(cat "$FAKE/out")"
grep -q "CardOut is ready at" "$FAKE/out" || fail "not reported ready: $(cat "$FAKE/out")"

if [ "$(id -u)" -ne 0 ]; then
	setup record-state-dir-read-only proxy cardout-blue
	mkdir -p "$FAKE/state"
	echo "current_image=cardout:old0000" >"$FAKE/state/rollback"
	chmod 500 "$FAKE/state"
	run_up CARDOUT_STATE_DIR="$FAKE/state" || fail "exit $?: $(cat "$FAKE/out")"
	chmod 700 "$FAKE/state"
	running cardout-green || fail "the switch did not happen"
	grep -q "warning: could not write to $FAKE/state, so no rollback record was written" "$FAKE/out" ||
		fail "no warning: $(cat "$FAKE/out")"
fi

setup record-failed-switch proxy cardout-blue
record="$repo/cardout-data/deploy/rollback"
touch "$FAKE/never-ready/cardout-green"
run_up && fail "make up succeeded"
[ -e "$record" ] && fail "a failed switch wrote a rollback record"

setup host-port
run_up CARDOUT_HOST_PORT=18080 || fail "exit $?"
grep -q "ready at http://localhost:18080$" "$FAKE/out" || fail "wrong URL: $(tail -1 "$FAKE/out")"

setup public-url
run_up CARDOUT_HOST_PORT=18080 CARDOUT_PUBLIC_URL=https://cards.example.com || fail "exit $?"
grep -q "ready at https://cards.example.com$" "$FAKE/out" || fail "wrong URL: $(tail -1 "$FAKE/out")"

# Published on loopback by default, a public URL on another host is unreachable until
# CARDOUT_HOST_BIND says where to publish: make up says so, and only then.
bind_warning="make up: warning: published on 127.0.0.1 only; set CARDOUT_HOST_BIND to the address your proxy or clients reach"
setup bind-warning
run_up CARDOUT_PUBLIC_URL=https://cards.example.com || fail "exit $?: $(cat "$FAKE/out")"
grep -qxF "$bind_warning" "$FAKE/out" || fail "no bind warning: $(cat "$FAKE/out")"
grep -q "ready at https://cards.example.com$" "$FAKE/out" || fail "wrong URL: $(tail -1 "$FAKE/out")"

setup bind-warning-env-file
echo 'CARDOUT_PUBLIC_URL="https://user@cards.example.com:8443/board"' >"$repo/.env"
run_up || fail "exit $?: $(cat "$FAKE/out")"
grep -qxF "$bind_warning" "$FAKE/out" || fail "no bind warning from .env: $(cat "$FAKE/out")"

setup bind-warning-lookalike
run_up CARDOUT_PUBLIC_URL=http://127.example.com || fail "exit $?: $(cat "$FAKE/out")"
grep -qxF "$bind_warning" "$FAKE/out" || fail "a name starting with 127. read as loopback: $(cat "$FAKE/out")"

setup bind-warning-bound
run_up CARDOUT_PUBLIC_URL=https://cards.example.com CARDOUT_HOST_BIND=0.0.0.0 || fail "exit $?: $(cat "$FAKE/out")"
grep -q "CARDOUT_HOST_BIND" "$FAKE/out" && fail "bind warning with the bind set: $(cat "$FAKE/out")"

setup bind-warning-bound-env-file
printf '%s\n' CARDOUT_PUBLIC_URL=https://cards.example.com CARDOUT_HOST_BIND=192.0.2.10 >"$repo/.env"
run_up || fail "exit $?: $(cat "$FAKE/out")"
grep -q "CARDOUT_HOST_BIND" "$FAKE/out" && fail "bind warning with the bind set in .env: $(cat "$FAKE/out")"
logged "curl http://192.0.2.10:8080/readyz" || fail "readiness not probed on the .env address"

setup bind-warning-empty-env-file
printf '%s\n' CARDOUT_PUBLIC_URL=https://cards.example.com CARDOUT_HOST_BIND= >"$repo/.env"
run_up || fail "exit $?: $(cat "$FAKE/out")"
grep -qxF "$bind_warning" "$FAKE/out" || fail "no bind warning for an empty bind in .env: $(cat "$FAKE/out")"

# An empty variable in the environment wins over .env, as it does for compose: loopback.
setup bind-warning-empty-env
printf '%s\n' CARDOUT_PUBLIC_URL=https://cards.example.com CARDOUT_HOST_BIND=192.0.2.10 >"$repo/.env"
run_up CARDOUT_HOST_BIND= || fail "exit $?: $(cat "$FAKE/out")"
grep -qxF "$bind_warning" "$FAKE/out" || fail "no bind warning for an empty bind over .env: $(cat "$FAKE/out")"
logged "curl http://127.0.0.1:8080/readyz" || fail "readiness not probed on loopback: $(cat "$FAKE/log")"
logged "curl http://192.0.2.10" && fail "readiness probed on the .env address compose does not use"

setup bind-warning-unset-url
run_up || fail "exit $?: $(cat "$FAKE/out")"
grep -q "CARDOUT_HOST_BIND" "$FAKE/out" && fail "bind warning without a public URL: $(cat "$FAKE/out")"

n=0
for url in http://localhost:8080 http://LOCALHOST http://board.localhost:8080/x http://127.0.0.1:8080 \
	http://127.8.9.10 "http://[::1]:8080" "http://user@[::1]/"; do
	n=$((n + 1))
	setup "bind-warning-loopback-$n"
	run_up CARDOUT_PUBLIC_URL="$url" || fail "exit $?: $(cat "$FAKE/out")"
	grep -q "CARDOUT_HOST_BIND" "$FAKE/out" && fail "bind warning for the loopback $url: $(cat "$FAKE/out")"
done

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
grep -q "rolling back to the previous version" "$FAKE/out" || fail "no ready message: $(cat "$FAKE/out")"
running cardout-blue || fail "cardout-blue was not started again"
logged "start id-cardout-blue" || fail "cardout-blue was not started again"
[ -e "$FAKE/exists/cardout-green" ] && fail "cardout-green was not removed"
grep -q "nothing to migrate back" "$FAKE/out" || fail "no unchanged schema message: $(cat "$FAKE/out")"
logged "migrate down-to" && fail "migrated down a schema the new version left alone"
[ "$(grep -c "$ready_probe" "$FAKE/log")" = 120 ] || fail "want 60 s of /readyz probes by default, got $(grep -c "$ready_probe" "$FAKE/log")"

# CARDOUT_READY_WAIT is how many seconds the new color gets to answer /readyz, two probes a
# second: on a switch, and through the proxy on a first start.
setup ready-wait proxy cardout-blue
touch "$FAKE/never-ready/cardout-green"
run_up CARDOUT_READY_WAIT=3 && fail "make up succeeded"
[ "$(grep -c "$ready_probe" "$FAKE/log")" = 6 ] || fail "want 6 probes in 3 s, got $(grep -c "$ready_probe" "$FAKE/log")"
running cardout-blue || fail "cardout-blue was not started again"

setup ready-wait-env-file
touch "$FAKE/never-ready/cardout-blue"
echo "CARDOUT_READY_WAIT=04" >"$repo/.env"
run_up && fail "make up succeeded"
grep -q "CardOut did not become ready" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
[ "$(grep -c "^curl " "$FAKE/log")" = 8 ] || fail "want 8 probes in 4 s, got $(grep -c "^curl " "$FAKE/log")"

for wait in 0 soon 1.5; do
	setup "ready-wait-invalid-$wait" proxy cardout-blue
	run_up CARDOUT_READY_WAIT="$wait" && fail "make up accepted CARDOUT_READY_WAIT=$wait"
	grep -q "make up: CARDOUT_READY_WAIT must be a whole number of seconds, 1 or more" "$FAKE/out" ||
		fail "no message: $(cat "$FAKE/out")"
	[ -s "$FAKE/log" ] && fail "docker ran: $(cat "$FAKE/log")"
done

# .env and the files in secrets/ hold credentials: make up names each one its group or
# others may read, and starts all the same.
setup modes
mkdir "$repo/secrets"
touch "$repo/.env" "$repo/secrets/app.pem" "$repo/secrets/other key.pem" "$repo/secrets/own.pem"
chmod 644 "$repo/.env"
chmod 640 "$repo/secrets/app.pem"
chmod 604 "$repo/secrets/other key.pem"
chmod 600 "$repo/secrets/own.pem"
echo token >"$repo/secrets/.token"
chmod 644 "$repo/secrets/.token"
mkdir "$repo/secrets/.cache"
run_up || fail "exit $?: $(cat "$FAKE/out")"
for file in .env secrets/app.pem "secrets/other key.pem"; do
	grep -qxF "make up: warning: $file is readable by other users; chmod 600 $file" "$FAKE/out" ||
		fail "no warning for $file: $(cat "$FAKE/out")"
done
grep -qxF "make up: warning: secrets/.token is readable by other users; chmod 600 secrets/.token" "$FAKE/out" ||
	fail "no warning for a dotfile: $(cat "$FAKE/out")"
grep -q "own.pem" "$FAKE/out" && fail "warned on a file only its owner reads: $(cat "$FAKE/out")"
[ "$(grep -c "is readable by other users" "$FAKE/out")" = 4 ] || fail "want 4 warnings: $(cat "$FAKE/out")"

setup modes-private
mkdir "$repo/secrets"
touch "$repo/.env" "$repo/secrets/app.pem"
chmod 600 "$repo/.env"
chmod 400 "$repo/secrets/app.pem"
run_up || fail "exit $?: $(cat "$FAKE/out")"
grep -q "is readable by other users" "$FAKE/out" && fail "warned on private files: $(cat "$FAKE/out")"

setup modes-none
run_up || fail "exit $?: $(cat "$FAKE/out")"
grep -q "is readable by other users" "$FAKE/out" && fail "warned without .env or secrets: $(cat "$FAKE/out")"

# The new version migrated the schema and then failed /readyz: the schema goes back to the
# version the previous binary expects, so it is ready again.
setup rollback proxy cardout-blue
touch "$FAKE/never-ready/cardout-green"
echo 6 >"$FAKE/migrates/cardout-green"
echo 5 >"$FAKE/binary/cardout-blue"
run_up && fail "make up succeeded"
[ "$(cat "$FAKE/schema")" = 5 ] || fail "schema left at $(cat "$FAKE/schema")"
before "migrate version" "force-recreate cardout-green" || fail "schema version not read before the switch: $(cat "$FAKE/log")"
before "migrate down-to 5" "start id-cardout-blue" || fail "previous version started before the rollback: $(cat "$FAKE/log")"
running cardout-blue || fail "cardout-blue was not started again"
[ -e "$FAKE/exists/cardout-green" ] && fail "cardout-green was not removed"
for step in "rollback: removing the new version (cardout-green)" \
	"rollback: migrating the schema down from version 6 to 5" \
	"rollback: the schema is back at version 5" \
	"rollback: starting the previous version (cardout-blue)" \
	"rollback: the previous version (cardout-blue) is ready again"; do
	grep -qF "$step" "$FAKE/out" || fail "no step \"$step\": $(cat "$FAKE/out")"
done

setup rollback-interrupted proxy cardout-blue
touch "$FAKE/interrupt-ready/cardout-green"
echo 6 >"$FAKE/migrates/cardout-green"
echo 5 >"$FAKE/binary/cardout-blue"
run_up && fail "make up succeeded"
[ "$(cat "$FAKE/schema")" = 5 ] || fail "schema left at $(cat "$FAKE/schema")"
grep -qF "is ready again" "$FAKE/out" || fail "previous version not ready: $(cat "$FAKE/out")"

setup rollback-down-fails proxy cardout-blue
touch "$FAKE/never-ready/cardout-green" "$FAKE/down-fail"
echo 6 >"$FAKE/migrates/cardout-green"
echo 5 >"$FAKE/binary/cardout-blue"
run_up && fail "make up succeeded"
grep -qF "migrate down-to 5 failed" "$FAKE/out" || fail "no down-to failure: $(cat "$FAKE/out")"
grep -qF "rollback failed" "$FAKE/out" || fail "no manual steps: $(cat "$FAKE/out")"
grep -qF "docker start id-cardout-blue" "$FAKE/out" || fail "manual steps miss the restart: $(cat "$FAKE/out")"
[ -e "$FAKE/exists/cardout-green" ] && fail "cardout-green was not removed"
logged "start id-cardout-blue" && fail "previous version started on a newer schema"

setup rollback-version-fails proxy cardout-blue
touch "$FAKE/version-fail"
run_up && fail "make up succeeded"
grep -qF "could not read the schema version" "$FAKE/out" || fail "no version message: $(cat "$FAKE/out")"
running cardout-blue || fail "cardout-blue was stopped"
[ -e "$FAKE/exists/cardout-green" ] && fail "cardout-green was started"

# make rollback goes back to the version the last make up replaced. The record names it; the
# image name typed back as CONFIRM is what lets it run.
# put_record writes the record of bbb2222 on schema 6 having replaced abc1234 on schema 5.
put_record() {
	record="$repo/cardout-data/deploy/rollback"
	mkdir -p "$repo/cardout-data/deploy"
	printf '%s\n' current_image=cardout:bbb2222 current_schema=6 "previous_image=${1-cardout:abc1234}" \
		"previous_schema=${2-5}" written=2026-01-01T00:00:00Z >"$record"
	echo 6 >"$FAKE/schema"
	cp "$record" "$FAKE/record-before"
}
unchanged() {
	cmp -s "$record" "$FAKE/record-before" || fail "the record changed: $(cat "$record")"
	[ -s "$FAKE/log" ] && fail "docker ran: $(cat "$FAKE/log")"
	running cardout-green || fail "cardout-green was stopped"
}
down_call="run --rm --no-deps --pull never -T cardout-blue migrate down-to 5"

setup rollback-make proxy cardout-green
put_record
echo 5 >"$FAKE/binary/cardout-blue"
run_cmd rollback cardout:abc1234 || fail "exit $?: $(cat "$FAKE/out")"
before "stop -t 20 cardout-blue cardout-green" "$down_call" || fail "migrated down with the server up: $(cat "$FAKE/log")"
before "$down_call" "docker tag -- cardout:abc1234 cardout:local " || fail "tagged before the schema went down: $(cat "$FAKE/log")"
before "docker tag -- cardout:abc1234 cardout:local " "up -d --no-build --no-deps --force-recreate cardout-blue" ||
	fail "blue started before the previous image was tagged: $(cat "$FAKE/log")"
before "docker image inspect -- cardout:abc1234 " "stop -t 20" || fail "stopped before the image was looked up"
[ "$(cat "$FAKE/schema")" = 5 ] || fail "schema left at $(cat "$FAKE/schema")"
running cardout-blue || fail "cardout-blue is not running"
running cardout-green && fail "cardout-green still running"
[ -e "$FAKE/exists/cardout-green" ] && fail "cardout-green was not removed"
logged "exec -T cardout-blue wget -qO- http://127.0.0.1:8080/readyz" || fail "blue's /readyz not awaited"
logged "curl http://127.0.0.1:8080/readyz" || fail "the proxy not awaited"
logged "update --restart=unless-stopped id-cardout-blue" || fail "restart policy not set"
logged "docker build" && fail "rollback built an image"
record_is "current_image=cardout:abc1234 current_schema=5 previous_image= previous_schema="
grep -qE '^written=[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$' "$record" || fail "no UTC time: $(cat "$record")"
grep -q '^written=2026-01-01T00:00:00Z$' "$record" && fail "the record kept its old time"
[ "$(mode "$record")" = "-rw-------" ] || fail "record mode: $(mode "$record")"
[ "$(ls -A "$repo/cardout-data/deploy")" = "rollback" ] || fail "state directory holds: $(ls -A "$repo/cardout-data/deploy")"
grep -q "CardOut is back on cardout:abc1234 at http://localhost:8080$" "$FAKE/out" || fail "not reported: $(cat "$FAKE/out")"
# A second rollback has no previous version to go to.
: >"$FAKE/log"
run_cmd rollback cardout:abc1234 && fail "rolled back twice"
grep -q "names no previous version" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
[ -s "$FAKE/log" ] && fail "docker ran: $(cat "$FAKE/log")"

setup rollback-make-blue proxy cardout-blue
put_record
run_cmd rollback cardout:abc1234 || fail "exit $?: $(cat "$FAKE/out")"
before "docker tag -- cardout:abc1234 cardout:local " "force-recreate cardout-blue" || fail "blue not recreated on the previous image"
running cardout-blue || fail "cardout-blue is not running"
logged "start id-cardout-blue" && fail "the replaced container was started again"

setup rollback-make-target proxy cardout-green
put_record
cp "$src/Makefile" "$repo/deploy/Makefile"
env -i PATH="$work/stub:/usr/bin:/bin" FAKE="$FAKE" \
	make -C "$repo/deploy" rollback CONFIRM=cardout:abc1234 >"$FAKE/out" 2>&1 || fail "exit $?: $(cat "$FAKE/out")"
logged "docker tag -- cardout:abc1234 cardout:local " || fail "CONFIRM not passed on"
: >"$FAKE/log"
env -i PATH="$work/stub:/usr/bin:/bin" FAKE="$FAKE" \
	make -C "$repo/deploy" rollback >"$FAKE/out" 2>&1 && fail "make rollback ran without CONFIRM"
[ -s "$FAKE/log" ] && fail "docker ran: $(cat "$FAKE/log")"

setup rollback-make-same-schema proxy cardout-green
put_record cardout:abc1234 6
run_cmd rollback cardout:abc1234 || fail "exit $?: $(cat "$FAKE/out")"
logged "migrate down-to" && fail "migrated down an unchanged schema"
before "stop -t 20 cardout-blue cardout-green" "docker tag -- cardout:abc1234 cardout:local " || fail "tagged with the server up"
running cardout-blue || fail "cardout-blue is not running"
record_is "current_image=cardout:abc1234 current_schema=6 previous_image= previous_schema="

setup rollback-make-state-dir proxy cardout-green
put_record
mkdir "$FAKE/state"
mv "$record" "$FAKE/state/rollback"
record="$FAKE/state/rollback"
env -i PATH="$work/stub:/usr/bin:/bin" HOME="$HOME" FAKE="$FAKE" CARDOUT_STATE_DIR="$FAKE/state" \
	bash "$repo/deploy/compose.sh" rollback cardout:abc1234 >"$FAKE/out" 2>&1 || fail "exit $?: $(cat "$FAKE/out")"
record_is "current_image=cardout:abc1234 current_schema=5 previous_image= previous_schema="

# Without CONFIRM, or with another image, the plan is printed and nothing runs.
plan_is() {
	for line in "  running:   cardout:bbb2222 (schema 6)" "  previous:  cardout:abc1234 (schema 5)" \
		"make rollback: the schema is migrated down to version 5; data written since the switch is kept." \
		"make rollback: CardOut is down while this runs." \
		"make rollback: to go ahead, run make rollback CONFIRM=cardout:abc1234"; do
		grep -qxF -- "$line" "$FAKE/out" || fail "plan lacks \"$line\": $(cat "$FAKE/out")"
	done
}
setup rollback-make-unconfirmed proxy cardout-green
put_record
run_cmd rollback && fail "rolled back without CONFIRM"
plan_is
unchanged

setup rollback-make-wrong-confirm proxy cardout-green
put_record
run_cmd rollback cardout:bbb2222 && fail "rolled back on the wrong CONFIRM"
grep -qF "CONFIRM=cardout:bbb2222 is not the previous image" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
plan_is
unchanged

setup rollback-make-no-record proxy cardout-green
run_cmd rollback cardout:abc1234 && fail "rolled back without a record"
grep -q "there is no rollback record at ./cardout-data/deploy/rollback" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
[ -s "$FAKE/log" ] && fail "docker ran: $(cat "$FAKE/log")"
[ -e "$repo/cardout-data" ] && fail "a refused rollback created the state directory"

setup rollback-make-no-previous proxy cardout-green
put_record "" ""
run_cmd rollback cardout:abc1234 && fail "rolled back to no previous image"
grep -q "names no previous version" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
unchanged

setup rollback-make-no-schema proxy cardout-green
put_record cardout:abc1234 ""
run_cmd rollback cardout:abc1234 && fail "rolled back to an unknown schema"
grep -q "names no schema version for cardout:abc1234" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
unchanged

setup rollback-make-image-missing proxy cardout-green
put_record
touch "$FAKE/image-missing"
run_cmd rollback cardout:abc1234 && fail "rolled back to a missing image"
grep -q "the image cardout:abc1234 is gone; nothing was changed" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
logged "stop" && fail "a missing image stopped the server"
running cardout-green || fail "cardout-green was stopped"
cmp -s "$record" "$FAKE/record-before" || fail "the record changed"

setup rollback-make-stop-fails proxy cardout-green
put_record
touch "$FAKE/stop-fail"
run_cmd rollback cardout:abc1234 && fail "rolled back with the server up"
grep -q "could not stop CardOut; nothing was changed" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
logged "migrate down-to" && fail "migrated down with the server up"
logged "docker tag" && fail "tagged with the server up"

setup rollback-make-version-fails proxy cardout-green
put_record
touch "$FAKE/version-fail"
run_cmd rollback cardout:abc1234 && fail "rolled back without the schema version"
grep -q "could not read the schema version; nothing was changed" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
running cardout-green || fail "cardout-green was not started again"
logged "docker tag" && fail "tagged without the schema version"

# A failed down migration leaves CardOut stopped and names the newest pre-upgrade snapshot
# with the command that restores it: a dump on the host for PostgreSQL, a file in the volume
# for SQLite.
setup rollback-make-down-fails postgres proxy cardout-green
put_record
touch "$FAKE/down-fail"
mkdir -p "$FAKE/snaps"
for day in 01 02; do echo old >"$FAKE/snaps/cardout-202601${day}T000000Z-schema5.dump"; done
env -i PATH="$work/stub:/usr/bin:/bin" HOME="$HOME" FAKE="$FAKE" "${pg_env[@]}" CARDOUT_SNAPSHOT_DIR="$FAKE/snaps" \
	bash "$repo/deploy/compose.sh" rollback cardout:abc1234 >"$FAKE/out" 2>&1 && fail "rollback succeeded"
newest="$FAKE/snaps/cardout-20260102T000000Z-schema5.dump"
for line in "make rollback: migrate down-to 5 failed; CardOut stays stopped and nothing serves" \
	"make rollback: the newest pre-upgrade dump is $newest" \
	"  make restore FILE=$newest" \
	"make rollback: then run make rollback CONFIRM=cardout:abc1234 again"; do
	grep -qxF -- "$line" "$FAKE/out" || fail "no line \"$line\": $(cat "$FAKE/out")"
done
running cardout-green && fail "the version on the newer schema was started again"
running cardout-blue && fail "cardout-blue was started"
logged "docker tag" && fail "tagged after a failed down migration"
logged "docker start" && fail "started after a failed down migration"
cmp -s "$record" "$FAKE/record-before" || fail "the record changed"
# The printed commands work as they are, with both colors stopped, and the rollback then finishes.
echo 12 >"$FAKE/objects"
run_printed || fail "exit $?: $(cat "$FAKE/out")"
before "ALTER DATABASE cardout RENAME TO cardout_aside_[0-9_]* " "createdb -U cardout -O cardout_app cardout " ||
	fail "the current database was not set aside first: $(cat "$FAKE/log")"
cmp -s "$newest" "$FAKE/restored" || fail "the printed commands did not restore $newest"
logged "docker start" && fail "the restore started a color"
rm -f "$FAKE/down-fail"
echo 5 >"$FAKE/schema"
run_env "${pg_env[@]}" bash "$repo/deploy/compose.sh" rollback cardout:abc1234 || fail "exit $?: $(cat "$FAKE/out")"
running cardout-blue || fail "the previous version is not running after the restore"

setup rollback-make-down-fails-no-dump postgres proxy cardout-green
put_record
touch "$FAKE/down-fail"
env -i PATH="$work/stub:/usr/bin:/bin" HOME="$HOME" FAKE="$FAKE" "${pg_env[@]}" \
	bash "$repo/deploy/compose.sh" rollback cardout:abc1234 >"$FAKE/out" 2>&1 && fail "rollback succeeded"
grep -qxF "make rollback: there is no pre-upgrade dump in ./cardout-data/snapshots" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
grep -qxF "  make restore FILE=<dump>" "$FAKE/out" || fail "no restore command: $(cat "$FAKE/out")"
[ -e "$repo/cardout-data/snapshots" ] && fail "a failed rollback created the snapshot directory"

# No dump is taken of an external database, and make restore does not reach it.
setup rollback-make-down-fails-external proxy cardout-green
put_record
touch "$FAKE/down-fail"
env -i PATH="$work/stub:/usr/bin:/bin" HOME="$HOME" FAKE="$FAKE" CARDOUT_DB_DRIVER=postgres POSTGRES_PASSWORD=s3cret-pass \
	"CARDOUT_DB_DSN=postgres://cardout:pw@db.example.com:5432/cardout" \
	bash "$repo/deploy/compose.sh" rollback cardout:abc1234 >"$FAKE/out" 2>&1 && fail "rollback succeeded"
for line in "make rollback: migrate down-to 5 failed; CardOut stays stopped and nothing serves" \
	"make rollback: the database is external, so make up took no pre-upgrade dump of it" \
	"make rollback: restore it from your own backup with pg_restore" \
	"make rollback: then run make rollback CONFIRM=cardout:abc1234 again"; do
	grep -qxF -- "$line" "$FAKE/out" || fail "no line \"$line\": $(cat "$FAKE/out")"
done
grep -q "make restore" "$FAKE/out" && fail "make restore named for an external database: $(cat "$FAKE/out")"
grep -q "stopped part-way" "$FAKE/out" && fail "two messages for one failure: $(cat "$FAKE/out")"

setup rollback-make-down-fails-sqlite proxy cardout-green
put_record
touch "$FAKE/down-fail"
echo /data/snapshots/cardout-20260102T000000.000Z.db >"$FAKE/volume-snapshot"
run_cmd rollback cardout:abc1234 && fail "rollback succeeded"
grep -qxF "make rollback: the newest pre-upgrade snapshot is /data/snapshots/cardout-20260102T000000.000Z.db, in the data volume" "$FAKE/out" ||
	fail "snapshot not named: $(cat "$FAKE/out")"
grep -qxF "make rollback: restore it with: deploy/compose.sh dc run --rm --no-deps cardout-blue restore --file /data/snapshots/cardout-20260102T000000.000Z.db" "$FAKE/out" ||
	fail "no restore command: $(cat "$FAKE/out")"
running cardout-green && fail "the version on the newer schema was started again"

setup rollback-make-down-fails-sqlite-unlisted proxy cardout-green
put_record
touch "$FAKE/down-fail"
run_cmd rollback cardout:abc1234 && fail "rollback succeeded"
grep -qF "restore --file /data/snapshots/<newest>.db" "$FAKE/out" || fail "no restore command: $(cat "$FAKE/out")"

# After the restore the schema is already the previous one: the same command finishes.
setup rollback-make-after-restore proxy
put_record
echo 5 >"$FAKE/schema"
run_cmd rollback cardout:abc1234 || fail "exit $?: $(cat "$FAKE/out")"
logged "migrate down-to" && fail "migrated down a restored schema"
running cardout-blue || fail "cardout-blue is not running"
record_is "current_image=cardout:abc1234 current_schema=5 previous_image= previous_schema="

setup rollback-make-tag-fails proxy cardout-green
put_record
touch "$FAKE/tag-fail"
run_cmd rollback cardout:abc1234 && fail "rollback succeeded"
grep -q "could not tag cardout:abc1234 as cardout:local; CardOut stays stopped" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
logged " up -d" && fail "started an image that was not tagged"
cmp -s "$record" "$FAKE/record-before" || fail "the record changed"

setup rollback-make-never-ready proxy cardout-green
put_record
touch "$FAKE/never-ready/cardout-blue"
env -i PATH="$work/stub:/usr/bin:/bin" HOME="$HOME" FAKE="$FAKE" CARDOUT_READY_WAIT=2 \
	bash "$repo/deploy/compose.sh" rollback cardout:abc1234 >"$FAKE/out" 2>&1 && fail "rollback succeeded"
grep -q "cardout:abc1234 did not become ready; see docker logs id-cardout-blue" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
[ "$(grep -c "exec -T cardout-blue wget -qO- http://127.0.0.1:8080/readyz" "$FAKE/log")" = 4 ] ||
	fail "want 4 probes in 2 s: $(grep -c readyz "$FAKE/log")"
cmp -s "$record" "$FAKE/record-before" || fail "the record changed"

setup rollback-make-ready-wait-invalid proxy cardout-green
put_record
env -i PATH="$work/stub:/usr/bin:/bin" HOME="$HOME" FAKE="$FAKE" CARDOUT_READY_WAIT=0 \
	bash "$repo/deploy/compose.sh" rollback cardout:abc1234 >"$FAKE/out" 2>&1 && fail "rollback accepted CARDOUT_READY_WAIT=0"
grep -q "make rollback: CARDOUT_READY_WAIT must be a whole number" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
unchanged

# Cut short once it has begun to change things, it says how to finish; the same command does.
setup rollback-make-interrupted-late proxy cardout-green
put_record
touch "$FAKE/interrupt-ready/cardout-blue"
run_cmd rollback cardout:abc1234 && fail "rollback succeeded"
grep -qxF "make rollback: stopped part-way; run make rollback CONFIRM=cardout:abc1234 again" "$FAKE/out" ||
	fail "no message: $(cat "$FAKE/out")"
running cardout-green && fail "the version on the newer schema was started again"
cmp -s "$record" "$FAKE/record-before" || fail "the record changed"
rm "$FAKE/interrupt-ready/cardout-blue"
run_cmd rollback cardout:abc1234 || fail "second run: exit $?: $(cat "$FAKE/out")"
grep -q "stopped part-way" "$FAKE/out" && fail "a finished rollback called part-way: $(cat "$FAKE/out")"
record_is "current_image=cardout:abc1234 current_schema=5 previous_image= previous_schema="

setup rollback-make-interrupted proxy cardout-green
put_record
touch "$FAKE/interrupt-run"
run_cmd rollback cardout:abc1234 && fail "rollback succeeded"
running cardout-green || fail "cardout-green was not started again"
logged "docker tag" && fail "tagged after an interrupt"
grep -q "stopped part-way" "$FAKE/out" && fail "an untouched rollback called part-way: $(cat "$FAKE/out")"

# Only an image name make up builds leaves the rollback record for a docker command: anything
# else, such as one docker would read as an option, refuses the rollback.
bad_case=0
for image in --help -f "cardout:abc1234 --force" "cardout:abc1234;id" evil/cardout:abc1234 cardout:ABC1234 \
	cardout: cardout:-dirty cardout:local cardout:abc1234-dirty-dirty; do
	bad_case=$((bad_case + 1))
	setup "rollback-make-bad-image-$bad_case" proxy cardout-green
	put_record "$image"
	run_cmd rollback "$image" && fail "rolled back to $image"
	grep -q "names a previous version that is not an image make up builds; nothing was changed" "$FAKE/out" ||
		fail "no message for $image: $(cat "$FAKE/out")"
	unchanged
done

for image in cardout:abc1234-dirty cardout:dev cardout:0123456789abcdef; do
	setup "rollback-make-image-${image#cardout:}" proxy cardout-green
	put_record "$image"
	run_cmd rollback "$image" || fail "exit $?: $(cat "$FAKE/out")"
	before "docker image inspect -- $image " "docker tag -- $image cardout:local " || fail "not tagged: $(cat "$FAKE/log")"
done

# make up removes the tag of the image before the previous one only when its name is one it builds.
bad_case=0
for image in --force -a "cardout:aaa1111 cardout:local" busybox; do
	bad_case=$((bad_case + 1))
	setup "record-bad-stale-$bad_case" proxy cardout-blue
	record="$FAKE/state/rollback"
	mkdir -p "$FAKE/state"
	printf '%s\n' current_image=cardout:aaa1111 current_schema=5 "previous_image=$image" previous_schema=5 >"$record"
	echo bbb2222 >"$FAKE/commit"
	run_up CARDOUT_STATE_DIR="$FAKE/state" || fail "exit $?: $(cat "$FAKE/out")"
	logged "docker rmi" && fail "docker rmi ran on $image: $(grep rmi "$FAKE/log")"
	record_is "current_image=cardout:bbb2222 current_schema=5 previous_image=cardout:aaa1111 previous_schema=5"
done

# A state directory its group or others may write to holds a record anyone could have
# replaced: make up writes none there and says so, and make rollback does not use one.
setup record-state-dir-writable proxy cardout-blue
mkdir -p "$FAKE/state"
echo "current_image=cardout:aaa1111" >"$FAKE/state/rollback"
chmod 777 "$FAKE/state"
run_up CARDOUT_STATE_DIR="$FAKE/state" || fail "exit $?: $(cat "$FAKE/out")"
running cardout-green || fail "the switch did not happen"
grep -qxF "make up: warning: $FAKE/state is writable by other users, so no rollback record was written; chmod 700 $FAKE/state" "$FAKE/out" ||
	fail "no warning: $(cat "$FAKE/out")"
[ -z "$(ls -A "$FAKE/state")" ] || fail "the state directory holds: $(ls -A "$FAKE/state")"
grep -q "CardOut is ready at" "$FAKE/out" || fail "not reported ready: $(cat "$FAKE/out")"

for bits in 770 707; do
	setup "rollback-make-state-dir-writable-$bits" proxy cardout-green
	put_record
	chmod "$bits" "$repo/cardout-data/deploy"
	run_cmd rollback cardout:abc1234 && fail "rolled back on a record others could have written"
	grep -qxF "make rollback: ./cardout-data/deploy is writable by other users, so its rollback record is not used; nothing was changed" "$FAKE/out" ||
		fail "no message: $(cat "$FAKE/out")"
	grep -q "chmod 700 ./cardout-data/deploy" "$FAKE/out" || fail "no chmod named: $(cat "$FAKE/out")"
	unchanged
done

# A failed down migration names no dump from a snapshot directory others may write to.
setup rollback-make-down-fails-dumps-writable postgres proxy cardout-green
put_record
touch "$FAKE/down-fail"
mkdir -p "$FAKE/snaps"
echo planted >"$FAKE/snaps/cardout-99990101T000000Z-schema5.dump"
chmod 777 "$FAKE/snaps"
env -i PATH="$work/stub:/usr/bin:/bin" HOME="$HOME" FAKE="$FAKE" "${pg_env[@]}" CARDOUT_SNAPSHOT_DIR="$FAKE/snaps" \
	bash "$repo/deploy/compose.sh" rollback cardout:abc1234 >"$FAKE/out" 2>&1 && fail "rollback succeeded"
grep -qxF "make rollback: $FAKE/snaps is writable by other users, so no dump in it is named; chmod 700 $FAKE/snaps" "$FAKE/out" ||
	fail "no message: $(cat "$FAKE/out")"
grep -q "99990101" "$FAKE/out" && fail "a dump others could have planted was named: $(cat "$FAKE/out")"

# make hands CONFIRM to compose.sh through the environment, from the root Makefile as from
# deploy's: a quote, $(...), make's $(shell ...) or backticks in it reach compose.sh as typed and
# run nothing.
setup rollback-make-confirm-shell proxy cardout-green
put_record
cp "$src/Makefile" "$repo/deploy/Makefile"
cp "$src/../Makefile" "$repo/Makefile"
# shellcheck disable=SC2016
typed='x"; touch pwned1; echo "$(touch pwned2)`touch pwned3`$(shell touch pwned4)$$'
for dir in "$repo" "$repo/deploy"; do
	env -i PATH="$work/stub:/usr/bin:/bin" HOME="$HOME" FAKE="$FAKE" \
		make -C "$dir" rollback "CONFIRM=$typed" >"$FAKE/out" 2>&1 && fail "make rollback succeeded in $dir"
	grep -qxF "make rollback: CONFIRM=$typed is not the previous image; nothing was changed" "$FAKE/out" ||
		fail "CONFIRM did not arrive as typed from $dir: $(cat "$FAKE/out")"
	[ -z "$(find "$repo" -name 'pwned*')" ] || fail "CONFIRM ran as shell from $dir: $(find "$repo" -name 'pwned*')"
	unchanged
done

# The same for FILE, ON_CONFLICT and REPLACE_DAMAGED: a file so named is written and read.
setup make-file-shell proxy cardout-blue
cp "$src/Makefile" "$repo/deploy/Makefile"
cp "$src/../Makefile" "$repo/Makefile"
mkdir -p "$FAKE/files"
run_make() {
	env -i PATH="$work/stub:/usr/bin:/bin" HOME="$HOME" FAKE="$FAKE" make -C "$dir" "$@" >"$FAKE/out" 2>&1
}
for dir in "$repo" "$repo/deploy"; do
	file="$FAKE/files/it's $typed"
	run_make backup "FILE=$file" || fail "make backup in $dir: $(cat "$FAKE/out")"
	[ -f "$file" ] || fail "no backup with the name typed from $dir: $(ls "$FAKE/files")"
	run_make restore "FILE=$file" || fail "make restore in $dir: $(cat "$FAKE/out")"
	grep -qF "restored $file;" "$FAKE/out" || fail "another file restored from $dir: $(cat "$FAKE/out")"
	run_make import "FILE=$file" ON_CONFLICT=replace || fail "make import in $dir: $(cat "$FAKE/out")"
	run_make export "FILE=$file.json" && [ -f "$file.json" ] || fail "make export in $dir: $(cat "$FAKE/out")"
	run_make import "FILE=$file" "ON_CONFLICT=$typed" && fail "ON_CONFLICT accepted in $dir"
	run_make restore "FILE=$file" "REPLACE_DAMAGED=$typed" && fail "REPLACE_DAMAGED accepted in $dir"
	[ -z "$(find "$repo" -name 'pwned*')" ] || fail "a name ran as shell from $dir: $(find "$repo" -name 'pwned*')"
	rm "$FAKE/files/"*
done
logged "import --file - --on-conflict=replace" || fail "ON_CONFLICT=replace not passed on"

# Docker refuses a container with more CPUs than the host has: make up says which setting to
# lower before it builds. Fractions count, and an unknown CPU count skips the check.
cpus_case=0
while read -r ncpu want vars; do
	cpus_case=$((cpus_case + 1))
	setup "cpus-$cpus_case" proxy cardout-blue
	echo "$ncpu" >"$FAKE/ncpu"
	# shellcheck disable=SC2086
	if run_up $vars; then got=ok; else got=$(grep "^make up: this host" "$FAKE/out" || cat "$FAKE/out"); fi
	case "$want" in
	ok) want=ok ;;
	both) want="make up: this host has $ncpu CPUs; set CARDOUT_CPUS and CARDOUT_PG_CPUS to $ncpu or less in .env" ;;
	*) want="make up: this host has $ncpu CPUs; set $want to $ncpu or less in .env" ;;
	esac
	[ "$got" = "$want" ] || fail "host $ncpu, $vars: want \"$want\", got \"$got\""
	if [ "$want" != ok ]; then
		logged "docker build\|compose" && fail "host $ncpu, $vars: something ran after the check: $(cat "$FAKE/log")"
	fi
done <<'CASES'
1 CARDOUT_CPUS
1 ok CARDOUT_CPUS=1
1 ok CARDOUT_CPUS=1.0
1 ok CARDOUT_CPUS=0.5
1 ok CARDOUT_CPUS=.5
1 CARDOUT_CPUS CARDOUT_CPUS=1.5
1 CARDOUT_CPUS CARDOUT_CPUS=1.01
2 ok
2 CARDOUT_CPUS CARDOUT_CPUS=3
4 ok CARDOUT_CPUS=4 CARDOUT_PG_CPUS=8
16 ok CARDOUT_CPUS=08
1 both CARDOUT_DB_DRIVER=postgres POSTGRES_PASSWORD=s3cret-pass
2 CARDOUT_PG_CPUS CARDOUT_DB_DRIVER=postgres POSTGRES_PASSWORD=s3cret-pass CARDOUT_PG_CPUS=2.5
1 CARDOUT_PG_CPUS CARDOUT_DB_DRIVER=postgres POSTGRES_PASSWORD=s3cret-pass CARDOUT_CPUS=1
1 ok CARDOUT_DB_DRIVER=postgres POSTGRES_PASSWORD=s3cret-pass CARDOUT_CPUS=1 CARDOUT_PG_CPUS=0.75
unknown ok
0 ok
1 ok CARDOUT_CPUS=two
CASES

setup cpus-env-file proxy cardout-blue
echo 1 >"$FAKE/ncpu"
echo 'CARDOUT_CPUS="1"' >"$repo/.env"
run_up || fail "CARDOUT_CPUS from .env not read: $(cat "$FAKE/out")"
before "docker info --format {{.NCPU}} " "docker build" || fail "the CPU count was not read before the build: $(cat "$FAKE/log")"

# The fixed waits grow with CARDOUT_READY_WAIT, and never shrink below their own length: the
# new color's /healthz, and the previous version coming back after a failed switch.
health_probe="exec -T cardout-green wget -qO- http://127.0.0.1:8081/healthz"
back_probe="exec -T cardout-blue wget -qO- http://127.0.0.1:8080/readyz"
while read -r wait health back; do
	setup "health-wait-$wait" proxy cardout-blue
	touch "$FAKE/health-fail/cardout-green"
	run_up CARDOUT_READY_WAIT="$wait" && fail "make up succeeded"
	[ "$(grep -c "$health_probe" "$FAKE/log")" = "$health" ] ||
		fail "want $health /healthz probes, got $(grep -c "$health_probe" "$FAKE/log")"

	setup "back-wait-$wait" proxy cardout-blue
	touch "$FAKE/never-ready/cardout-green" "$FAKE/never-ready/cardout-blue"
	run_up CARDOUT_READY_WAIT="$wait" && fail "make up succeeded"
	grep -q "the previous version (cardout-blue) did not become ready" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
	[ "$(grep -c "$back_probe" "$FAKE/log")" = "$back" ] ||
		fail "want $back /readyz probes of the previous version, got $(grep -c "$back_probe" "$FAKE/log")"
done <<'CASES'
3 60 120
40 80 120
70 140 140
CASES

setup down proxy cardout-blue
env -i PATH="$work/stub:/usr/bin:/bin" FAKE="$FAKE" bash "$repo/deploy/compose.sh" down >/dev/null 2>&1 ||
	fail "exit $?"
logged "compose --project-directory . -f deploy/compose.yaml --profile green --profile pg down --remove-orphans" || fail "down keeps orphans"

setup ready-default
run_up || fail "exit $?: $(cat "$FAKE/out")"
logged "curl http://127.0.0.1:8080/readyz" || fail "readiness not probed on loopback"

setup bind-loopback
run_up CARDOUT_HOST_BIND=127.0.0.1 || fail "exit $?: $(cat "$FAKE/out")"
logged "curl http://127.0.0.1:8080/readyz" || fail "readiness not probed on the bound address"

setup bind-address proxy cardout-blue
run_up CARDOUT_HOST_BIND=192.0.2.10 CARDOUT_HOST_PORT=18080 || fail "exit $?: $(cat "$FAKE/out")"
logged "curl http://192.0.2.10:18080/readyz" || fail "switch did not probe the bound address"

setup bind-ipv6
run_up CARDOUT_HOST_BIND=::1 || fail "exit $?: $(cat "$FAKE/out")"
logged "curl http://\[::1\]:8080/readyz" || fail "IPv6 bind not bracketed"

setup pg-placeholder
run_up CARDOUT_DB_DRIVER=postgres POSTGRES_PASSWORD=change-me && fail "make up started on the placeholder password"
grep -q "set POSTGRES_PASSWORD=<password> in .env" "$FAKE/out" || fail "refusal does not say what to set: $(cat "$FAKE/out")"
[ -s "$FAKE/log" ] && fail "docker ran: $(cat "$FAKE/log")"

# POSTGRES_PASSWORD is the superuser cardout's: it goes into the DSN only when that connects as cardout.
for user in cardout cardout_app; do
	setup "pg-placeholder-dsn-$user"
	run_up CARDOUT_DB_DRIVER=postgres POSTGRES_PASSWORD=change-me CARDOUT_APP_DB_PASSWORD=app-pass \
		"CARDOUT_DB_DSN=postgres://$user:app-pass@postgres:5432/cardout?sslmode=disable" &&
		fail "make up started on the placeholder password"
	want="CARDOUT_DB_DSN as cardout_app takes CARDOUT_APP_DB_PASSWORD instead"
	if [ "$user" = "cardout" ]; then
		want="use the same password in CARDOUT_DB_DSN"
	fi
	grep -qF "set POSTGRES_PASSWORD=<password> in .env; $want." "$FAKE/out" ||
		fail "wrong password named for the DSN: $(cat "$FAKE/out")"
done

setup pg-unset
run_up CARDOUT_DB_DRIVER=postgres && fail "make up started without a password"
grep -q "set POSTGRES_PASSWORD=<password> in .env" "$FAKE/out" || fail "refusal does not say what to set: $(cat "$FAKE/out")"
[ -s "$FAKE/log" ] && fail "docker ran: $(cat "$FAKE/log")"

setup pg-env-file-placeholder
printf 'CARDOUT_DB_DRIVER=postgres\nPOSTGRES_PASSWORD="change-me"\n' >"$repo/.env"
run_up && fail "make up started on the placeholder password in .env"
[ -s "$FAKE/log" ] && fail "docker ran: $(cat "$FAKE/log")"

setup pg-allow-weak
run_up CARDOUT_DB_DRIVER=postgres POSTGRES_PASSWORD=change-me CARDOUT_ALLOW_WEAK_PG_PASSWORD=1 ||
	fail "exit $?: $(cat "$FAKE/out")"
grep -q "warning: POSTGRES_PASSWORD" "$FAKE/out" || fail "no weak password warning"
running postgres || fail "postgres is not running"

setup pg-allow-weak-env-file
printf 'CARDOUT_DB_DRIVER=postgres\nPOSTGRES_PASSWORD=change-me\nCARDOUT_ALLOW_WEAK_PG_PASSWORD=1\n' >"$repo/.env"
run_up || fail "exit $?: $(cat "$FAKE/out")"
grep -q "warning: POSTGRES_PASSWORD" "$FAKE/out" || fail "no weak password warning"
running postgres || fail "postgres is not running"

# Postgres has no default password and refuses an empty one, so the flag cannot start it unset.
setup pg-allow-weak-unset
printf 'CARDOUT_DB_DRIVER=postgres\nCARDOUT_ALLOW_WEAK_PG_PASSWORD=1\n' >"$repo/.env"
run_up && fail "make up started without a password"
grep -q "set POSTGRES_PASSWORD=<password> in .env" "$FAKE/out" || fail "refusal does not say what to set: $(cat "$FAKE/out")"
[ -s "$FAKE/log" ] && fail "docker ran: $(cat "$FAKE/log")"

setup pg-allow-weak-not-one
run_up CARDOUT_DB_DRIVER=postgres POSTGRES_PASSWORD=change-me CARDOUT_ALLOW_WEAK_PG_PASSWORD=yes &&
	fail "make up started with CARDOUT_ALLOW_WEAK_PG_PASSWORD=yes"

setup pg-set
run_up CARDOUT_DB_DRIVER=postgres POSTGRES_PASSWORD=s3cret-pass || fail "exit $?: $(cat "$FAKE/out")"
grep -q "POSTGRES_PASSWORD" "$FAKE/out" && fail "warned on a set password"

# An environment variable set to nothing is final for compose, which then runs its default:
# SQLite, and the SQLite file for the DSN.
setup pg-driver-empty-env
echo 'CARDOUT_DB_DRIVER=postgres' >"$repo/.env"
run_up CARDOUT_DB_DRIVER= || fail "exit $?: $(cat "$FAKE/out")"
logged "--profile pg" && fail "started the pg profile past an empty CARDOUT_DB_DRIVER"
logged "$snapshot_call 5" || fail "no SQLite snapshot on an empty CARDOUT_DB_DRIVER: $(cat "$FAKE/log")"

setup pg-dsn-empty-env postgres proxy cardout-blue
printf '%s\n' CARDOUT_DB_DRIVER=postgres POSTGRES_PASSWORD=s3cret-pass \
	"CARDOUT_DB_DSN=postgres://cardout:s3cret-pass@postgres:5432/cardout" >"$repo/.env"
run_up CARDOUT_DB_DSN= || fail "exit $?: $(cat "$FAKE/out")"
logged "pg_dump" && fail "dumped the compose database past an empty CARDOUT_DB_DSN"
running cardout-green || fail "cardout-green is not running"

# The role on the compose PostgreSQL: service mode on the superuser stops before the build.
svc_env=(CARDOUT_MODE=service CARDOUT_ADMINS=octocat CARDOUT_DB_DRIVER=postgres POSTGRES_PASSWORD=s3cret-pass
	CARDOUT_APP_DB_PASSWORD=app-pass)
super_dsn="CARDOUT_DB_DSN=postgres://cardout:s3cret-pass@postgres:5432/cardout?sslmode=disable"
app_dsn="CARDOUT_DB_DSN=postgres://cardout_app:app-pass@postgres:5432/cardout?sslmode=disable"
role_refused() {
	local line
	for line in "as cardout, a superuser" "connect as cardout_app instead" \
		"the password in CARDOUT_APP_DB_PASSWORD" "CARDOUT_ALLOW_RLS_BYPASS=1 starts on the superuser anyway"; do
		grep -q -- "$line" "$FAKE/out" || fail "refusal lacks \"$line\": $(cat "$FAKE/out")"
	done
	[ -s "$FAKE/log" ] && fail "docker ran: $(cat "$FAKE/log")"
	return 0
}

setup pg-role-superuser
run_up "${svc_env[@]}" "$super_dsn" && fail "make up started service mode on the superuser"
role_refused

setup pg-role-superuser-keywords
run_up "${svc_env[@]}" "CARDOUT_DB_DSN=host=postgres user='cardout' password=s3cret-pass dbname=cardout" &&
	fail "make up started service mode on the superuser of a keyword DSN"
role_refused

setup pg-role-superuser-env-file
printf '%s\n' "${svc_env[@]}" "$super_dsn" >"$repo/.env"
run_up && fail "make up started service mode on the superuser in .env"
role_refused

# A comment after the value is not part of it, as compose reads .env.
setup pg-role-superuser-env-file-comment
printf '%s\n' "${svc_env[@]}" "$super_dsn" | sed 's/^CARDOUT_MODE=service$/CARDOUT_MODE=service # production/' >"$repo/.env"
grep -qx 'CARDOUT_MODE=service # production' "$repo/.env" || fail "the case lost its comment"
run_up && fail "make up read the comment after CARDOUT_MODE as part of the mode"
role_refused

setup pg-role-superuser-allowed
run_up "${svc_env[@]}" "$super_dsn" CARDOUT_ALLOW_RLS_BYPASS=1 || fail "exit $?: $(cat "$FAKE/out")"
running cardout-blue || fail "cardout-blue is not running"

setup pg-role-superuser-allowed-not-one
run_up "${svc_env[@]}" "$super_dsn" CARDOUT_ALLOW_RLS_BYPASS=yes &&
	fail "make up started with CARDOUT_ALLOW_RLS_BYPASS=yes"
role_refused

# An environment variable set to nothing reaches the container empty, whatever .env says.
setup pg-role-superuser-allowed-empty-env
echo 'CARDOUT_ALLOW_RLS_BYPASS=1' >"$repo/.env"
run_up "${svc_env[@]}" "$super_dsn" CARDOUT_ALLOW_RLS_BYPASS= && fail "make up read .env past an empty variable"
role_refused

setup pg-role-superuser-standalone
run_up "${pg_env[@]}" || fail "exit $?: $(cat "$FAKE/out")"
running cardout-blue || fail "cardout-blue is not running"

# The server's own check covers a database on another host, which needs no app role of ours.
setup pg-role-external
run_up CARDOUT_MODE=service CARDOUT_ADMINS=octocat CARDOUT_DB_DRIVER=postgres POSTGRES_PASSWORD=s3cret-pass \
	"CARDOUT_DB_DSN=postgres://cardout:s3cret-pass@db.example.com:5432/cardout" || fail "exit $?: $(cat "$FAKE/out")"
running cardout-blue || fail "cardout-blue is not running"

setup pg-role-app
run_up "${svc_env[@]}" "$app_dsn" || fail "exit $?: $(cat "$FAKE/out")"
running cardout-blue || fail "cardout-blue is not running"
running postgres || fail "postgres is not running"

# The postgres container creates cardout_app on a new volume only, so make up stops without
# the password it creates it with, whatever role and mode CardOut would run on.
app_password_refused() {
	local line
	for line in "CARDOUT_APP_DB_PASSWORD is unset or the placeholder change-me" \
		"creates the role cardout_app with it when it sets up a new volume, and only then" \
		"set CARDOUT_APP_DB_PASSWORD=<password> in .env"; do
		grep -q -- "$line" "$FAKE/out" || fail "refusal lacks \"$line\": $(cat "$FAKE/out")"
	done
	[ -s "$FAKE/log" ] && fail "docker ran: $(cat "$FAKE/log")"
	return 0
}
for password in "" change-me; do
	setup "pg-role-app-password-${password:-empty}"
	run_up "${svc_env[@]}" "$app_dsn" CARDOUT_APP_DB_PASSWORD="$password" &&
		fail "make up started on cardout_app with the password \"$password\""
	app_password_refused

	setup "pg-role-superuser-standalone-password-${password:-empty}"
	run_up "${pg_env[@]}" CARDOUT_APP_DB_PASSWORD="$password" &&
		fail "make up started a standalone install with the app password \"$password\""
	app_password_refused
done

setup pg-role-app-password-unset
run_up CARDOUT_DB_DRIVER=postgres POSTGRES_PASSWORD=s3cret-pass "$super_dsn" &&
	fail "make up started a standalone install without the app password"
app_password_refused

setup pg-role-app-password-env-file
printf '%s\n' "${pg_env[@]}" >"$repo/.env"
run_up CARDOUT_APP_DB_PASSWORD= && fail "make up read .env past an empty CARDOUT_APP_DB_PASSWORD"
app_password_refused

# The weak-password flag is for POSTGRES_PASSWORD alone.
setup pg-role-app-password-allow-weak
run_up "${pg_env[@]}" CARDOUT_APP_DB_PASSWORD=change-me CARDOUT_ALLOW_WEAK_PG_PASSWORD=1 &&
	fail "CARDOUT_ALLOW_WEAK_PG_PASSWORD let the app role's placeholder through"
app_password_refused

setup pg-role-sqlite
run_up CARDOUT_MODE=service CARDOUT_ADMINS=octocat "$super_dsn" || fail "exit $?: $(cat "$FAKE/out")"

# Service mode reviews each new repository unless CARDOUT_REPO_REVIEW=0, and the server refuses
# to start on that with no CardOut admin: make up stops before the build.
admins_refused() {
	grep -q "repository review is on but CARDOUT_ADMINS is empty" "$FAKE/out" ||
		fail "refusal does not say why: $(cat "$FAKE/out")"
	grep -q "set CARDOUT_ADMINS=<login> or CARDOUT_REPO_REVIEW=0" "$FAKE/out" ||
		fail "refusal does not say what to set: $(cat "$FAKE/out")"
	[ -s "$FAKE/log" ] && fail "docker ran: $(cat "$FAKE/log")"
	return 0
}

setup admins-unset
run_up CARDOUT_MODE=service && fail "make up started a review no one could approve"
admins_refused

setup admins-review-on
run_up CARDOUT_MODE=service CARDOUT_REPO_REVIEW=1 && fail "make up started with CARDOUT_REPO_REVIEW=1 and no admin"
admins_refused

setup admins-blank
run_up CARDOUT_MODE=service "CARDOUT_ADMINS= , ," && fail "make up took a list of no login for an admin"
admins_refused

setup admins-env-file
printf 'CARDOUT_MODE=service\nCARDOUT_REPO_REVIEW=1\n' >"$repo/.env"
run_up && fail "make up started on .env with no admin"
admins_refused

setup admins-env-file-comment
printf 'CARDOUT_MODE=service # production\n' >"$repo/.env"
run_up && fail "make up read the comment after CARDOUT_MODE as part of the mode"
admins_refused

setup admins-empty-env
printf 'CARDOUT_ADMINS=octocat\n' >"$repo/.env"
run_up CARDOUT_MODE=service CARDOUT_ADMINS= && fail "make up read .env past an empty CARDOUT_ADMINS"
admins_refused

setup admins-set
run_up CARDOUT_MODE=service "CARDOUT_ADMINS= octocat, hubot" || fail "exit $?: $(cat "$FAKE/out")"
running cardout-blue || fail "cardout-blue is not running"

setup admins-set-env-file
printf 'CARDOUT_MODE=service\nCARDOUT_ADMINS="octocat"\n' >"$repo/.env"
run_up || fail "exit $?: $(cat "$FAKE/out")"

setup admins-review-off
run_up CARDOUT_MODE=service CARDOUT_REPO_REVIEW=0 || fail "exit $?: $(cat "$FAKE/out")"
running cardout-blue || fail "cardout-blue is not running"

# Outside service mode the review is off whatever is set.
setup admins-standalone
run_up CARDOUT_REPO_REVIEW=1 || fail "exit $?: $(cat "$FAKE/out")"

# The server names a value that is neither 1 nor 0 when it starts.
setup admins-review-invalid
run_up CARDOUT_MODE=service CARDOUT_REPO_REVIEW=yes || fail "exit $?: $(cat "$FAKE/out")"
grep -q "CARDOUT_ADMINS" "$FAKE/out" && fail "blamed CARDOUT_ADMINS for an invalid CARDOUT_REPO_REVIEW"

setup sqlite-no-warning
run_up || fail "exit $?"
grep -q "POSTGRES_PASSWORD" "$FAKE/out" && fail "warned without the pg profile"

setup switch-interrupted proxy cardout-blue
touch "$FAKE/interrupt-ready/cardout-green"
run_up && fail "make up succeeded"
running cardout-blue || fail "cardout-blue was not started again"
[ -e "$FAKE/exists/cardout-green" ] && fail "cardout-green was not removed"

setup switch-interrupted-twice proxy cardout-blue
touch "$FAKE/interrupt-ready/cardout-green" "$FAKE/interrupt-stop/cardout-green"
run_up && fail "make up succeeded"
running cardout-blue || fail "a second TERM during cleanup kept cardout-blue down"
[ -e "$FAKE/exists/cardout-green" ] && fail "cardout-green was not removed"

board="$work/board-in.json"
echo '{}' >"$board"

setup import proxy cardout-blue
run_cmd import "$board" replace || fail "exit $?: $(cat "$FAKE/out")"
running cardout-blue || fail "cardout-blue was not started again"

setup import-restart-fails proxy cardout-blue
touch "$FAKE/start-fail"
run_cmd import "$board" replace && fail "import succeeded with the board down"
grep -q "could not start the previous version" "$FAKE/out" || fail "no restart error: $(cat "$FAKE/out")"

setup import-interrupted proxy cardout-blue
touch "$FAKE/interrupt-run"
run_cmd import "$board" replace && fail "import succeeded"
running cardout-blue || fail "cardout-blue was not started again"
logged "start id-cardout-blue" || fail "cardout-blue was not started again"

setup export proxy cardout-blue
mkdir -p "$FAKE/export"
run_cmd export "$FAKE/export/board.json" || fail "exit $?: $(cat "$FAKE/out")"
[ "$(ls "$FAKE/export")" = "board.json" ] || fail "export left: $(ls "$FAKE/export")"

setup export-interrupted proxy cardout-blue
mkdir -p "$FAKE/export"
touch "$FAKE/interrupt-export"
run_cmd export "$FAKE/export/board.json" && fail "export succeeded"
[ -z "$(ls "$FAKE/export")" ] || fail "export left: $(ls "$FAKE/export")"

setup backup proxy cardout-blue
mkdir -p "$FAKE/backup"
run_cmd backup "$FAKE/backup/cardout.db" || fail "exit $?: $(cat "$FAKE/out")"
[ "$(ls "$FAKE/backup")" = "cardout.db" ] || fail "backup left: $(ls "$FAKE/backup")"
[ "$(cat "$FAKE/backup/cardout.db")" = "SQLite format 3" ] || fail "backup content: $(cat "$FAKE/backup/cardout.db")"
logged "exec -T cardout-blue cardout backup --file -" || fail "backup did not read the running color"

setup backup-stopped
mkdir -p "$FAKE/backup"
run_cmd backup "$FAKE/backup/cardout.db" || fail "exit $?: $(cat "$FAKE/out")"
[ "$(cat "$FAKE/backup/cardout.db")" = "SQLite format 3" ] || fail "backup content: $(cat "$FAKE/backup/cardout.db")"
logged "run --rm --no-deps --pull never -T cardout-blue backup --file -" || fail "backup did not run a one-off container"

setup backup-exists proxy cardout-blue
mkdir -p "$FAKE/backup"
echo keep >"$FAKE/backup/cardout.db"
run_cmd backup "$FAKE/backup/cardout.db" && fail "backup overwrote a file"
[ "$(cat "$FAKE/backup/cardout.db")" = "keep" ] || fail "existing file changed"

# The compose PostgreSQL is dumped whole, and restored into an empty database as the DSN's role.
pg_app=("${pg_env[@]}" "CARDOUT_DB_DSN=postgres://cardout_app:app-pass@postgres:5432/cardout?sslmode=disable")
pg_external=(CARDOUT_DB_DRIVER=postgres "CARDOUT_DB_DSN=postgres://cardout:pw@db.example.com:5432/cardout")
setup backup-pg postgres proxy cardout-blue
mkdir -p "$FAKE/backup"
run_env "${pg_app[@]}" bash "$repo/deploy/compose.sh" backup "$FAKE/backup/cardout.dump" || fail "exit $?: $(cat "$FAKE/out")"
logged "exec -T postgres pg_dump -U cardout -d cardout -Fc --lock-wait-timeout=60s sum=" || fail "no pg_dump: $(cat "$FAKE/log")"
[ "$(ls -A "$FAKE/backup")" = "cardout.dump" ] || fail "backup left: $(ls -A "$FAKE/backup")"
[ "$(cat "$FAKE/backup/cardout.dump")" = "PGDMP" ] || fail "backup content: $(cat "$FAKE/backup/cardout.dump")"
[ "$(mode "$FAKE/backup/cardout.dump")" = "-rw-------" ] || fail "backup mode: $(mode "$FAKE/backup/cardout.dump")"
logged " stop " && fail "a backup stopped something"

for how in dump-fail dump-empty dump-bad dump-cut dump-foreign; do
	setup "backup-pg-$how" postgres proxy cardout-blue
	mkdir -p "$FAKE/backup"
	touch "$FAKE/$how"
	run_env "${pg_app[@]}" bash "$repo/deploy/compose.sh" backup "$FAKE/backup/cardout.dump" && fail "backup succeeded"
	grep -q "could not dump the database" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
	[ -z "$(ls -A "$FAKE/backup")" ] || fail "backup left: $(ls -A "$FAKE/backup")"
done

# Others who may write to the directory could plant a file there between the check and the end.
setup backup-dir-writable proxy cardout-blue
mkdir -p "$FAKE/backup"
chmod 1777 "$FAKE/backup"
run_cmd backup "$FAKE/backup/cardout.db" && fail "backup into a directory others write to"
grep -q "is writable by other users, so no backup was written there" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
[ -z "$(ls -A "$FAKE/backup")" ] || fail "backup left: $(ls -A "$FAKE/backup")"

# A name taken while the backup ran is neither replaced nor followed, nor is a dangling symlink,
# and a share without hard links gets its backup all the same.
for links in yes no; do
	setup "backup-planted-links-$links" postgres proxy cardout-blue
	mkdir -p "$FAKE/backup" "$FAKE/elsewhere" "$FAKE/bin"
	path="$work/stub:/usr/bin:/bin"
	if [ "$links" = no ]; then
		printf '#!/bin/sh\n[ "$1" = -n ] && exit 1\nexec /bin/ln "$@"\n' >"$FAKE/bin/ln"
		chmod +x "$FAKE/bin/ln"
		path="$FAKE/bin:$path"
	fi
	run_env "${pg_app[@]}" PATH="$path" bash "$repo/deploy/compose.sh" backup "$FAKE/backup/good.dump" || fail "exit $?: $(cat "$FAKE/out")"
	[ "$(ls -A "$FAKE/backup")" = good.dump ] && [ "$(cat "$FAKE/backup/good.dump")" = PGDMP ] || fail "backup left: $(ls -A "$FAKE/backup")"
	echo "$FAKE/backup/bad.dump" >"$FAKE/plant"
	run_env "${pg_app[@]}" PATH="$path" bash "$repo/deploy/compose.sh" backup "$FAKE/backup/bad.dump" && fail "backup over a planted symlink"
	grep -q "bad.dump was created meanwhile" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
	[ -L "$FAKE/backup/bad.dump" ] && [ -z "$(ls -A "$FAKE/elsewhere")" ] || fail "the symlink was followed or replaced"
	[ "$(ls -A "$FAKE/backup" | wc -l)" -eq 2 ] || fail "backup left: $(ls -A "$FAKE/backup")"
	rm "$FAKE/plant"
	rmdir "$FAKE/elsewhere"
	: >"$FAKE/log"
	run_env "${pg_app[@]}" PATH="$path" bash "$repo/deploy/compose.sh" backup "$FAKE/backup/bad.dump" && fail "backup over a dangling symlink"
	logged "pg_dump" && fail "dumped for a name that is taken"
done

# The temp files killed runs left are removed after a day, and nothing named otherwise is.
old_tmp() {
	local name
	for name in .cardout-tmp.aB3dE6 .cardout-tmp.long123 .cardout-tmp.x .dump.aB3dE6 cardout.db.backup; do
		echo mine >"$1/$name"
		touch -t 202601010000 "$1/$name"
	done
	echo new >"$1/.cardout-tmp.nEw123"
}
kept=".cardout-tmp.long123 .cardout-tmp.nEw123 .cardout-tmp.x .dump.aB3dE6 cardout.db.backup"
setup sweep-backup proxy cardout-blue
mkdir -p "$FAKE/backup"
old_tmp "$FAKE/backup"
run_cmd backup "$FAKE/backup/z.db" || fail "exit $?: $(cat "$FAKE/out")"
[ "$(ls -A "$FAKE/backup" | LC_ALL=C sort | xargs)" = "$kept z.db" ] || fail "left: $(ls -A "$FAKE/backup")"

setup sweep-snapshots postgres proxy cardout-blue
mkdir -p "$FAKE/snaps"
old_tmp "$FAKE/snaps"
touch "$FAKE/dump-fail"
run_up "${pg_env[@]}" CARDOUT_SNAPSHOT_DIR="$FAKE/snaps" && fail "make up succeeded without a dump"
[ -e "$FAKE/snaps/.cardout-tmp.aB3dE6" ] || fail "a failed dump removed files"
rm "$FAKE/dump-fail"
run_up "${pg_env[@]}" CARDOUT_SNAPSHOT_DIR="$FAKE/snaps" || fail "exit $?: $(cat "$FAKE/out")"
[ "$(ls -A "$FAKE/snaps" | grep -vE "^$dump_name\$" | LC_ALL=C sort | xargs)" = "$kept" ] || fail "left: $(ls -A "$FAKE/snaps")"

# One lock keeps a backup and make up, rollback or restore apart. hold takes it from outside, as a
# running command does.
hold() {
	# shellcheck disable=SC2016
	perl -MFcntl=:flock -e 'open(my $d, "<&=", 0) or die; flock($d, LOCK_EX) or die; open(my $f, ">", $ARGV[0]); close $f; sleep 600' \
		"$FAKE/held" <"$repo" &
	holder=$!
	disown "$holder" # no word from bash when it is killed
	while [ ! -e "$FAKE/held" ]; do
		kill -0 "$holder" 2>/dev/null || { fail "the lock was not taken"; return; }
		/bin/sleep 0.05
	done
}
# release kills the holder outright, so a lock that outlived it would show.
release() {
	while kill -9 "$holder" 2>/dev/null; do /bin/sleep 0.05; done
}
for what in up rollback restore put-back; do
	setup "lock-$what" postgres proxy cardout-blue
	put_record
	echo PGDMP-archive >"$FAKE/in.dump"
	case "$what" in
	rollback) arg=cardout:abc1234 ;;
	restore) arg="$FAKE/in.dump" ;;
	*) arg=cardout_aside_20260101_000000 ;;
	esac
	hold
	run_env "${pg_app[@]}" bash "$repo/deploy/compose.sh" "$what" "$arg" && fail "$what ran beside a backup"
	grep -q "$what: a backup is running" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
	[ -s "$FAKE/log" ] && fail "docker ran: $(cat "$FAKE/log")"
	run_cmd down || fail "make down waits for the lock: $(cat "$FAKE/out")"
	release
	run_env "${pg_app[@]}" bash "$repo/deploy/compose.sh" "$what" "$arg" || true
	grep -q "a backup is running" "$FAKE/out" && fail "the lock outlived its holder"
done

# A backup waits, first in vain and then until the holder is gone, and locks for its dump; the
# scheduled job, which runs it, does not lock itself out.
setup lock-backup postgres proxy cardout-blue
mkdir -p "$FAKE/backup" "$FAKE/bin"
hold
run_env "${pg_app[@]}" bash "$repo/deploy/compose.sh" backup "$FAKE/backup/a.dump" && fail "a backup ran beside make up"
[ "$(grep -c "waiting for a running make up" "$FAKE/out")" = 1 ] && grep -q "make backup: a backup is running, or another make up" "$FAKE/out" ||
	fail "no message: $(cat "$FAKE/out")"
[ -s "$FAKE/log" ] && fail "docker ran: $(cat "$FAKE/log")"
printf '#!/bin/sh\nkill -9 %s 2>/dev/null\nexit 0\n' "$holder" >"$FAKE/bin/sleep"
chmod +x "$FAKE/bin/sleep"
echo "$repo" >"$FAKE/probe-lock"
run_env "${pg_app[@]}" PATH="$FAKE/bin:$work/stub:/usr/bin:/bin" bash "$repo/deploy/compose.sh" backup "$FAKE/backup/a.dump" ||
	fail "exit $?: $(cat "$FAKE/out")"
release
[ -e "$FAKE/backup/a.dump" ] || fail "no backup after the wait"
[ -e "$FAKE/lock-held" ] || fail "the dump ran without the lock"

# Where nothing can lock, make up says so and goes on.
setup lock-unavailable proxy cardout-blue
mkdir -p "$FAKE/bin"
for tool in flock perl; do
	printf '#!/bin/sh\nexit 2\n' >"$FAKE/bin/$tool"
	chmod +x "$FAKE/bin/$tool"
done
run_up PATH="$FAKE/bin:$work/stub:/usr/bin:/bin" || fail "exit $?: $(cat "$FAKE/out")"
grep -q "make up: warning: could not lock" "$FAKE/out" || fail "no warning: $(cat "$FAKE/out")"

echo PGDMP-archive >"$work/in.dump"
for what in backup restore; do
	setup "$what-pg-external" proxy cardout-blue
	file="$work/in.dump"
	[ "$what" = backup ] && file="$FAKE/out.dump"
	run_env "${pg_external[@]}" bash "$repo/deploy/compose.sh" "$what" "$file" && fail "$what ran on an external database"
	grep -q "external database; back it up with pg_dump and restore it with pg_restore" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
	[ -s "$FAKE/log" ] && fail "docker ran: $(cat "$FAKE/log")"
	[ -e "$FAKE/out.dump" ] && fail "a file was written"
done

setup restore-pg postgres proxy
run_env "${pg_app[@]}" bash "$repo/deploy/compose.sh" restore "$work/in.dump" || fail "exit $?: $(cat "$FAKE/out")"
before "pg_restore -f /dev/null" "pg_restore -U cardout_app --no-owner -d cardout --single-transaction --exit-on-error sum=" ||
	fail "not checked and then restored in one transaction: $(cat "$FAKE/log")"
cmp -s "$work/in.dump" "$FAKE/restored" || fail "pg_restore did not read the file"
logged "psql -X -U cardout_app -d dbname=cardout options=-csearch_path=pg_catalog " || fail "objects not counted as the role: $(cat "$FAKE/log")"
grep -q "superuser" "$FAKE/out" && fail "cardout_app called a superuser"
grep -q "^restored $work/in.dump; run make up to start CardOut" "$FAKE/out" || fail "no make up hint: $(cat "$FAKE/out")"
logged "docker start" && fail "a color was started"

# On the superuser the dump's SQL cannot be held back, so make restore says so.
setup restore-pg-superuser postgres proxy
run_env "${pg_env[@]}" bash "$repo/deploy/compose.sh" restore "$work/in.dump" || fail "exit $?: $(cat "$FAKE/out")"
grep -q "warning: CARDOUT_DB_DSN connects as the superuser cardout" "$FAKE/out" || fail "no warning: $(cat "$FAKE/out")"

setup restore-pg-no-user postgres proxy
run_env "${pg_env[@]}" CARDOUT_DB_DSN=postgres://postgres/cardout bash "$repo/deploy/compose.sh" restore "$work/in.dump" && fail "restored as no one"
grep -q "CARDOUT_DB_DSN names no user" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"

# A new host starts PostgreSQL only with the settings its volume is set up with, once.
for unset in CARDOUT_APP_DB_PASSWORD POSTGRES_PASSWORD; do
	setup "restore-pg-without-$unset"
	run_env "${pg_app[@]}" "$unset=" bash "$repo/deploy/compose.sh" restore "$work/in.dump" && fail "restored without $unset"
	grep -q "^make restore: $unset is unset" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
	logged " up -d" && fail "PostgreSQL was started: $(cat "$FAKE/log")"
done

# A server without the role is named, with commands that create it.
setup restore-pg-role-missing postgres proxy
touch "$FAKE/role-missing"
run_env "${pg_app[@]}" bash "$repo/deploy/compose.sh" restore "$work/in.dump" && fail "restored without the role"
grep -qF 'PostgreSQL has no login role "cardout_app", which CARDOUT_DB_DSN connects as; nothing was changed' "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
grep -qxF "  deploy/compose.sh dc --profile pg exec -T postgres sh /docker-entrypoint-initdb.d/10-cardout-app.sh </dev/null" "$FAKE/out" ||
	fail "no command creates the role: $(cat "$FAKE/out")"
[ -e "$FAKE/restored" ] && fail "restored without the role"

setup restore-pg-down
run_env "${pg_app[@]}" bash "$repo/deploy/compose.sh" restore "$work/in.dump" || fail "exit $?: $(cat "$FAKE/out")"
before "up -d --no-build postgres" "pg_restore --list" || fail "PostgreSQL not started first: $(cat "$FAKE/log")"
[ -e "$FAKE/exists/cardout-blue" ] && fail "a restore started CardOut"

# What cannot be restored stops and changes nothing.
for how in dump-bad dump-cut dump-foreign objects-fail; do
	setup "restore-pg-$how" postgres proxy cardout-blue
	touch "$FAKE/$how"
	run_env "${pg_app[@]}" bash "$repo/deploy/compose.sh" restore "$work/in.dump" && fail "restore succeeded"
	want="is not a complete pg_dump -Fc archive of a CardOut database; nothing was changed"
	[ "$how" = objects-fail ] && want="could not read the database; nothing was changed"
	grep -q "$want" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
	logged " stop " && fail "CardOut was stopped"
	[ -e "$FAKE/restored" ] && fail "restored"
done

# A database in use is refused with the commands that set it aside, which then work as printed,
# for a dump whose path has a space as well.
setup restore-pg-not-empty postgres proxy cardout-blue
echo 12 >"$FAKE/objects"
mkdir -p "$FAKE/my dumps"
cp "$work/in.dump" "$FAKE/my dumps/in.dump"
run_env "${pg_app[@]}" bash "$repo/deploy/compose.sh" restore "$FAKE/my dumps/in.dump" && fail "restored over a database in use"
grep -q "a dump is restored only into an empty one; nothing was changed" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
logged " stop \|ALTER DATABASE\|createdb\|dropdb" && fail "something was changed: $(cat "$FAKE/log")"
[ -e "$FAKE/restored" ] && fail "restored over a database in use"
running cardout-blue || fail "cardout-blue was stopped"
run_printed || fail "exit $?: $(cat "$FAKE/out")"
before "stop cardout-blue cardout-green" "ALTER DATABASE cardout RENAME TO " || fail "renamed with CardOut up: $(cat "$FAKE/log")"
cmp -s "$work/in.dump" "$FAKE/restored" || fail "the printed commands did not restore the dump"

# put-back undoes the printed commands, wherever they stopped, and drops only an empty database.
for after in rename createdb; do
	setup "put-back-$after" postgres proxy cardout-blue
	echo 12 >"$FAKE/objects"
	run_env "${pg_app[@]}" bash "$repo/deploy/compose.sh" restore "$work/in.dump" && fail "restored over a database in use"
	[ "$after" = createdb ] && touch "$FAKE/restore-fail"
	[ "$after" = rename ] && sed -i.bak '/createdb/d' "$FAKE/out"
	run_printed && fail "the restore succeeded"
	[ "$(grep -c '^  deploy/compose.sh put-back cardout_aside_[0-9]*_[0-9]*$' "$FAKE/out")" = 1 ] ||
		fail "the failed restore does not say how to go back: $(cat "$FAKE/out")"
	run_printed put-back || fail "exit $?: $(cat "$FAKE/out")"
	[ "$(cat "$FAKE/objects")" = 12 ] && [ ! -e "$FAKE/aside" ] && [ ! -e "$FAKE/no-db" ] || fail "the database is not back: $(cat "$FAKE/log")"
	[ "$after" = rename ] && logged "dropdb" && fail "dropped a database that is not there"
done

setup put-back-in-use postgres proxy
echo 12 >"$FAKE/objects"
echo cardout_aside_20260101_000000 >"$FAKE/aside"
run_env "${pg_app[@]}" bash "$repo/deploy/compose.sh" put-back cardout_aside_20260101_000000 && fail "put back over a database in use"
grep -q "is not empty, or could not be read; nothing was changed" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
logged "dropdb" && fail "dropped a database in use"
rm "$FAKE/objects" "$FAKE/aside"
run_env "${pg_app[@]}" bash "$repo/deploy/compose.sh" put-back cardout_aside_20260101_000000 && fail "put back a missing database"
logged "dropdb" && fail "dropped cardout with nothing to put back"
run_env "${pg_app[@]}" bash "$repo/deploy/compose.sh" put-back 'x" OR' && fail "put back any name"
grep -q "name the database to put back" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"

setup restore-pg-running postgres proxy cardout-blue
run_env "${pg_app[@]}" bash "$repo/deploy/compose.sh" restore "$work/in.dump" && fail "restored under a running color"
grep -q "CardOut is running; nothing was changed" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
[ -e "$FAKE/restored" ] && fail "restored under a running color"

setup restore-pg-restore-fail postgres proxy
touch "$FAKE/restore-fail"
run_env "${pg_app[@]}" bash "$repo/deploy/compose.sh" restore "$work/in.dump" && fail "restore succeeded"
grep -q "it was rolled back and the database is still empty" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
grep -q "^restored \|interrupted" "$FAKE/out" && fail "two outcomes for one failure: $(cat "$FAKE/out")"

setup restore-pg-interrupted postgres proxy
touch "$FAKE/interrupt-restore"
rc=0
run_env "${pg_app[@]}" bash "$repo/deploy/compose.sh" restore "$work/in.dump" || rc=$?
[ "$rc" -eq 143 ] || fail "want exit 143, got $rc"
grep -q "either still empty or fully restored" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"

# Only the database cardout is dumped and restored, so a DSN on another one stops make up,
# backup and restore. Without a name the server takes the user's.
name_case=0
while read -r want dsn; do
	name_case=$((name_case + 1))
	for what in up backup restore; do
		setup "db-name-$name_case-$what" postgres proxy
		file="$work/in.dump"
		[ "$what" = backup ] && file="$FAKE/out.dump"
		rc=0
		run_env "${pg_env[@]}" CARDOUT_DB_DSN="$dsn" bash "$repo/deploy/compose.sh" "$what" "$file" || rc=$?
		if [ "$want" = cardout ]; then
			[ "$rc" -eq 0 ] || fail "$dsn refused: $(cat "$FAKE/out")"
			continue
		fi
		[ "$rc" -ne 0 ] || fail "$dsn accepted"
		grep -qF "make $what: CARDOUT_DB_DSN connects to the database \"$want\"" "$FAKE/out" || fail "$dsn: $(cat "$FAKE/out")"
		case "$what" in
		up) hint="name cardout in CARDOUT_DB_DSN" ;;
		backup) hint="pg_dump -U cardout -d $want " ;;
		restore) hint="pg_restore -U cardout(_app)? --no-owner -d $want " ;;
		esac
		grep -qE -- "$hint" "$FAKE/out" || fail "no way out named: $(cat "$FAKE/out")"
		grep -q "s3cret" "$FAKE/out" && fail "the DSN's password was printed"
		[ -s "$FAKE/log" ] && fail "docker ran: $(cat "$FAKE/log")"
		[ -e "$FAKE/out.dump" ] && fail "a file was written"
	done
done <<'DSNS'
board postgres://cardout_app:s3cret@postgres:5432/board
board postgres://cardout_app:s3cret@postgres:5432/board?sslmode=disable
board postgres://cardout_app:s3cret@postgres/cardout?sslmode=disable&dbname=board
board host=postgres user=cardout_app password=s3cret dbname=board
board host=postgres user=cardout dbname = 'board' password=s3cret
cardout_app postgres://cardout_app:s3cret@postgres:5432
cardout_app postgres://cardout_app:s3cret@postgres:5432/?sslmode=disable
cardout_app host=postgres user=cardout_app password=s3cret
cardout postgres://cardout:s3cret@postgres:5432
cardout postgres://cardout_app:s3cret@postgres:5432/cardout?application_name=a/b
cardout host=postgres user=cardout_app password=s3cret dbname='cardout' sslmode=disable
DSNS

setup restore-pg-damaged postgres proxy cardout-blue
run_env "${pg_app[@]}" bash "$repo/deploy/compose.sh" restore "$work/in.dump" 1 && fail "REPLACE_DAMAGED accepted on postgres"
grep -q "REPLACE_DAMAGED is for SQLite only" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
[ -s "$FAKE/log" ] && fail "docker ran: $(cat "$FAKE/log")"

# The scheduled job.
hook=https://hooks.example.com/services/T0/B0/s3cret
# run_backup runs it into $FAKE/off with the settings given.
run_backup() { run_env CARDOUT_BACKUP_DIR="$FAKE/off" "$@" bash "$repo/deploy/backup.sh"; }
# make_off makes that directory with the file that marks it, and job_files lists the others in it.
make_off() { mkdir -p "$FAKE/off" && touch "$FAKE/off/.cardout-backup"; }
job_files() { ls -A "$FAKE/off" | grep -vx '\.cardout-backup' || true; }
job_name='cardout-[0-9]{8}T[0-9]{6}Z'
# alerted passes when the one alert says $1, with the webhook URL in curl's input alone.
alerted() {
	grep -qE "^\{\"text\":\"CardOut backup failed on [A-Za-z0-9._-]*: $1\"\}\$" "$FAKE/alert-args" 2>/dev/null ||
		fail "no alert \"$1\": $(cat "$FAKE/alert-args" "$FAKE/out" 2>&1)"
	grep -qxF "url = \"$hook\"" "$FAKE/alert-config" || fail "the alert went elsewhere: $(cat "$FAKE/alert-config")"
	! grep -q "s3cret" "$FAKE/alert-args" "$FAKE/out" || fail "the webhook URL leaked"
}

for driver in sqlite postgres; do
	setup "job-$driver" postgres proxy cardout-blue
	make_off
	vars=(CARDOUT_DB_DRIVER=sqlite) ext=db
	[ "$driver" = postgres ] && vars=("${pg_app[@]}") ext=dump
	run_backup "${vars[@]}" CARDOUT_ALERT_SLACK_WEBHOOK="$hook" || fail "exit $?: $(cat "$FAKE/out")"
	[ "$(job_files | grep -cE "^$job_name\.$ext\$")" = 1 ] && [ "$(job_files | wc -l)" -eq 1 ] ||
		fail "want one .$ext backup, got: $(job_files)"
	[ "$(mode "$(echo "$FAKE/off"/*)")" = "-rw-------" ] || fail "mode: $(mode "$(echo "$FAKE/off"/*)")"
	[ -e "$FAKE/alert-args" ] && fail "a good backup alerted"
done

# Pruning counts both kinds, leaves every file the job did not name, and never removes the new
# backup, even when a file has a later date.
setup job-keep proxy cardout-blue
make_off
mkdir "$FAKE/off/cardout-20250101T000000Z.db"
for day in 01 02 03; do echo old >"$FAKE/off/cardout-202601${day}T000000Z.db"; done
echo old >"$FAKE/off/cardout-20260104T000000Z.dump"
echo old >"$FAKE/off/cardout-20990101T000000Z.db"
for mine in cardout-mine.db cardout-20260101T000000Z.db.bak cardout-20260101T000000Z-schema5.dump notes.txt; do echo mine >"$FAKE/off/$mine"; done
ln -s notes.txt "$FAKE/off/cardout-20260101T000001Z.db"
run_backup CARDOUT_BACKUP_KEEP=03 || fail "exit $?: $(cat "$FAKE/out")"
got=$(job_files | sed -E "s/^cardout-20(2[6-9]|[3-8][0-9])(0[2-9]|1[0-2])[0-9]{2}T[0-9]{6}Z\.db\$/new/" | sort | tr '\n' ' ')
want=$(printf '%s\n' cardout-20250101T000000Z.db cardout-20260101T000000Z-schema5.dump cardout-20260101T000000Z.db.bak \
	cardout-20260101T000001Z.db cardout-20260104T000000Z.dump cardout-20990101T000000Z.db cardout-mine.db new notes.txt | sort | tr '\n' ' ')
[ "$got" = "$want" ] || fail "want $want, got $got"

setup job-keep-default proxy cardout-blue
make_off
for day in 01 02 03 04 05 06 07 08 09 10 11 12 13 14 15; do echo old >"$FAKE/off/cardout-202601${day}T000000Z.db"; done
run_backup || fail "exit $?: $(cat "$FAKE/out")"
[ "$(job_files | wc -l)" -eq 14 ] || fail "want 14 kept by default, got: $(job_files)"

setup job-fails postgres proxy cardout-blue
make_off
for day in 01 02 03; do echo old >"$FAKE/off/cardout-202601${day}T000000Z.dump"; done
touch "$FAKE/dump-fail"
run_backup "${pg_app[@]}" CARDOUT_BACKUP_KEEP=1 CARDOUT_ALERT_SLACK_WEBHOOK="$hook" && fail "the job passed without a backup"
[ "$(job_files | wc -l)" -eq 3 ] || fail "a failed job changed the backups: $(job_files)"
alerted "no backup was written; see the log of the job"

# A dump that could not be restored, as of an empty database, alerts and prunes nothing.
setup job-dump-foreign postgres proxy cardout-blue
make_off
for day in 01 02 03; do echo old >"$FAKE/off/cardout-202601${day}T000000Z.dump"; done
touch "$FAKE/dump-foreign"
run_backup "${pg_app[@]}" CARDOUT_BACKUP_KEEP=1 CARDOUT_ALERT_SLACK_WEBHOOK="$hook" && fail "the job passed on a useless dump"
[ "$(job_files | wc -l)" -eq 3 ] || fail "a failed job changed the backups: $(job_files)"
alerted "no backup was written; see the log of the job"

# An unmounted share is an empty directory: without the marker file nothing is written.
setup job-dir-unmarked proxy cardout-blue
mkdir -p "$FAKE/off"
run_backup CARDOUT_ALERT_SLACK_WEBHOOK="$hook" && fail "the job wrote to a directory without the marker"
[ -z "$(ls -A "$FAKE/off")" ] || fail "a backup was written: $(ls -A "$FAKE/off")"
alerted "CARDOUT_BACKUP_DIR holds no file \.cardout-backup; mount the share, or if this is the right directory create the file once with touch"

# The alert is tried three times.
for times in 2 3; do
	setup "job-alert-retry-$times" proxy cardout-blue
	echo "$times" >"$FAKE/alert-fail"
	rc=0
	run_env CARDOUT_ALERT_SLACK_WEBHOOK="$hook" bash "$repo/deploy/backup.sh" || rc=$?
	[ "$(wc -l <"$FAKE/alert-tries")" -eq 3 ] || fail "want 3 tries, got $(wc -l <"$FAKE/alert-tries")"
	alerted "CARDOUT_BACKUP_DIR is not set"
	[ "$times" = 2 ] && want=79 || want=1
	[ "$rc" = "$want" ] || fail "want exit $want, got $rc"
done

# backup.sh alert, which systemd runs when the job failed, needs no backup directory and no docker.
# It keeps quiet when the job's status says that it alerted itself.
for status in "" 1 79; do
	setup "job-alert-unit-$status"
	run_env MONITOR_EXIT_STATUS="$status" CARDOUT_ALERT_SLACK_WEBHOOK="$hook" bash "$repo/deploy/backup.sh" alert || fail "exit $?: $(cat "$FAKE/out")"
	[ -s "$FAKE/log" ] && fail "docker ran: $(cat "$FAKE/log")"
	if [ "$status" = 79 ]; then
		[ -e "$FAKE/alert-args" ] && fail "alerted twice"
	else
		alerted "the job did not finish; see the journal of cardout-backup.service"
	fi
done
case_name=job-units
grep -qx "OnFailure=cardout-backup-alert.service" "$src/systemd/cardout-backup.service" || fail "nothing alerts when the unit fails"
grep -qx "ExecStart=/bin/bash deploy/backup.sh alert" "$src/systemd/cardout-backup-alert.service" || fail "the alert unit does not alert"
grep -qE "^(Requires|BindsTo|Requisite)=.*docker\.service" "$src/systemd/cardout-backup.service" &&
	fail "without Docker the job is not run, and the alert unit gets the status of the run before"
grep -q "^Requires=" "$src/systemd/cardout-backup-alert.service" && fail "the alert unit needs another unit"

setup job-fails-alert-fails postgres proxy cardout-blue
make_off
touch "$FAKE/dump-fail" "$FAKE/alert-fail"
run_backup "${pg_app[@]}" CARDOUT_ALERT_SLACK_WEBHOOK="$hook" && fail "the job passed without a backup"
grep -q "could not post the alert to Slack" "$FAKE/out" || fail "no message: $(cat "$FAKE/out")"
grep -q "s3cret" "$FAKE/out" && fail "the webhook URL leaked"

setup job-fails-bad-webhook postgres proxy cardout-blue
make_off
touch "$FAKE/dump-fail"
run_backup "${pg_app[@]}" CARDOUT_ALERT_SLACK_WEBHOOK=$'https://a.example/s3cret"\noutput = "x' && fail "the job passed without a backup"
[ -e "$FAKE/alert-args" ] && fail "curl ran on a URL with a quote"
grep -q "s3cret" "$FAKE/out" && fail "the webhook URL leaked"

for keep in 0 00 many -1 18446744073709551617; do
	setup "job-keep-invalid-$keep" proxy cardout-blue
	make_off
	echo old >"$FAKE/off/cardout-20260101T000000Z.db"
	run_backup CARDOUT_BACKUP_KEEP="$keep" CARDOUT_ALERT_SLACK_WEBHOOK="$hook" && fail "CARDOUT_BACKUP_KEEP=$keep accepted"
	[ "$(job_files)" = "cardout-20260101T000000Z.db" ] || fail "backups changed: $(job_files)"
	alerted "CARDOUT_BACKUP_KEEP must be a whole number of 1 or more"
done

# The settings come from .env as well, as the timer gives none.
setup job-dir-unset proxy cardout-blue
printf '%s\n' "CARDOUT_ALERT_SLACK_WEBHOOK=$hook # alerts" >"$repo/.env"
run_env bash "$repo/deploy/backup.sh" && fail "the job passed without CARDOUT_BACKUP_DIR"
alerted "CARDOUT_BACKUP_DIR is not set"

setup job-dir-missing proxy cardout-blue
run_backup CARDOUT_ALERT_SLACK_WEBHOOK="$hook" && fail "the job passed without its directory"
[ -e "$FAKE/off" ] && fail "the job created its directory, which may be an unmounted share"
alerted "CARDOUT_BACKUP_DIR is not a directory; create it, or mount it"

setup job-dir-writable proxy cardout-blue
make_off
chmod 770 "$FAKE/off"
run_backup CARDOUT_ALERT_SLACK_WEBHOOK="$hook" && fail "the job used a directory others write to"
[ -z "$(job_files)" ] || fail "a backup was written: $(job_files)"
alerted "CARDOUT_BACKUP_DIR is writable by other users; chmod 700 it"

# The same filesystem as Docker's data is a warning, not a failure; df is a stub for another one.
for where in same other unknown; do
	setup "job-disk-$where" proxy cardout-blue
	make_off
	mkdir -p "$FAKE/docker-data" "$FAKE/bin"
	[ "$where" = unknown ] || echo "$FAKE/docker-data" >"$FAKE/docker-root"
	path="$work/stub:/usr/bin:/bin"
	if [ "$where" = other ]; then
		printf '#!/bin/sh\necho header\ncase "$*" in *docker-data) echo /dev/a ;; *) echo /dev/b ;; esac\n' >"$FAKE/bin/df"
		chmod +x "$FAKE/bin/df"
		path="$FAKE/bin:$path"
	fi
	run_backup PATH="$path" || fail "exit $?: $(cat "$FAKE/out")"
	got=$(grep -o "is on the same filesystem as Docker's data (\|could not tell whether" "$FAKE/out" || true)
	case "$where" in
	same) want="is on the same filesystem as Docker's data (" ;;
	other) want="" ;;
	unknown) want="could not tell whether" ;;
	esac
	[ "$got" = "$want" ] || fail "want \"$want\", got: $(cat "$FAKE/out")"
done

setup restore proxy cardout-blue
run_cmd restore "$board" || fail "exit $?: $(cat "$FAKE/out")"
logged "run --rm --no-deps --pull never -T cardout-blue restore --file -" || fail "restore not run"
before "stop -t 20 cardout-blue cardout-green" "cardout-blue restore --file -" || fail "restore ran with the server up"
running cardout-blue || fail "cardout-blue was not started again"

grep -q -- "--replace-damaged" "$FAKE/log" && fail "--replace-damaged passed unasked"
grep -q "kept in the volume as cardout.db.pre-restore-<time>$" "$FAKE/out" || fail "kept copy not named: $(cat "$FAKE/out")"

setup restore-damaged proxy cardout-blue
run_cmd restore "$board" 1 || fail "exit $?: $(cat "$FAKE/out")"
before "stop -t 20 cardout-blue cardout-green" "cardout-blue restore --file - --replace-damaged" || fail "restore ran with the server up"
grep -q "cardout.db.pre-restore-<time>.damaged" "$FAKE/out" || fail "moved files not named: $(cat "$FAKE/out")"
running cardout-blue || fail "cardout-blue was not started again"

grep -q "was not running" "$FAKE/out" && fail "a running CardOut called not running"

setup restore-damaged-not-running proxy
run_cmd restore "$board" 1 || fail "exit $?: $(cat "$FAKE/out")"
grep -q "^restored " "$FAKE/out" || fail "restored not printed: $(cat "$FAKE/out")"
grep -q "CardOut was not running; run make up to start it" "$FAKE/out" || fail "no make up hint: $(cat "$FAKE/out")"

setup restore-damaged-stop-fails proxy cardout-blue
touch "$FAKE/stop-fail"
run_cmd restore "$board" 1 && fail "restore succeeded with the server up"
grep -q "could not stop CardOut" "$FAKE/out" || fail "failed stop not named: $(cat "$FAKE/out")"
grep -q "stays stopped" "$FAKE/out" && fail "CardOut called stopped: $(cat "$FAKE/out")"
logged "restore --file -" && fail "restore ran with the server up"

setup restore-damaged-make proxy cardout-blue
cp "$src/Makefile" "$repo/deploy/Makefile"
env -i PATH="$work/stub:/usr/bin:/bin" FAKE="$FAKE" \
	make -C "$repo/deploy" restore FILE="$board" REPLACE_DAMAGED=1 >"$FAKE/out" 2>&1 || fail "exit $?: $(cat "$FAKE/out")"
logged "cardout-blue restore --file - --replace-damaged" || fail "REPLACE_DAMAGED=1 not passed on"

setup restore-damaged-interrupted proxy cardout-blue
touch "$FAKE/interrupt-run"
run_cmd restore "$board" 1 && fail "restore succeeded"
running cardout-blue && fail "cardout-blue was started, perhaps on no database"
grep -q "run it again before make up" "$FAKE/out" || fail "no hint to run it again: $(cat "$FAKE/out")"

setup restore-damaged-value proxy cardout-blue
run_cmd restore "$board" yes && fail "REPLACE_DAMAGED=yes accepted"
logged "stop" && fail "a wrong REPLACE_DAMAGED stopped the server"

setup restore-interrupted proxy cardout-blue
touch "$FAKE/interrupt-run"
run_cmd restore "$board" && fail "restore succeeded"
running cardout-blue || fail "cardout-blue was not started again"

setup restore-missing proxy cardout-blue
run_cmd restore "$work/no-such-backup.db" && fail "restore of a missing file succeeded"
logged "stop" && fail "a missing backup stopped the server"

setup dc-passthrough proxy cardout-blue
run_cmd dc ps --status running || fail "dc ps failed"
logged "compose --project-directory . -f deploy/compose.yaml ps --status running" || fail "dc does not run compose on deploy/compose.yaml"

# The hints compose.sh prints and the README run deploy/compose.sh itself, not bash compose.sh.
for script in compose.sh backup.sh; do
	[ -x "$src/$script" ] || { case_name=executable; fail "deploy/$script is not executable"; }
done

root="$(cd "$src/.." && pwd)"

# The init script of the postgres image, against a stub psql that records its arguments and
# the SQL on its input: psql reads the password from its environment, so it is in neither, and
# the script fails without a password or when psql does.
case_name=app-role-init
init="$src/postgres/10-cardout-app.sh"
[ -x "$init" ] || fail "deploy/postgres/10-cardout-app.sh is not executable"
mkdir -p "$work/init"
printf '#!/bin/sh\nprintf "%%s\\n" "$@" >"$OUT/args"\ncat >"$OUT/sql"\n[ ! -e "$OUT/psql-fail" ]\n' >"$work/init/psql"
chmod +x "$work/init/psql"
run_init() {
	rm -f "$work/init/args" "$work/init/sql"
	env -i PATH="$work/init:/usr/bin:/bin" OUT="$work/init" POSTGRES_USER=cardout POSTGRES_DB=cardout "$@" \
		sh "$init" >"$work/init/out" 2>&1
}
run_init "CARDOUT_APP_DB_PASSWORD=p'ss word" || fail "exit $?: $(cat "$work/init/out")"
grep -q "ss word" "$work/init/args" && fail "the password is in psql's arguments: $(cat "$work/init/args")"
grep -qx "ON_ERROR_STOP=1" "$work/init/args" || fail "psql goes on after an error: $(cat "$work/init/args")"
grep -qx '\\getenv app_password CARDOUT_APP_DB_PASSWORD' "$work/init/sql" ||
	fail "psql does not read the password from its environment: $(cat "$work/init/sql")"
grep -qx "CREATE ROLE cardout_app LOGIN PASSWORD :'app_password' NOSUPERUSER NOBYPASSRLS;" "$work/init/sql" ||
	fail "role not created as a bound login: $(cat "$work/init/sql")"
grep -qx "ALTER DATABASE cardout OWNER TO cardout_app;" "$work/init/sql" || fail "database not given to the role"
grep -q "ss word" "$work/init/sql" && fail "the password is in the SQL text"
touch "$work/init/psql-fail"
run_init CARDOUT_APP_DB_PASSWORD=app-pass && fail "the init script passed though psql failed"
rm -f "$work/init/psql-fail"
run_init && fail "the init script passed without a password"
[ -e "$work/init/args" ] && fail "psql ran without a password"
grep -q "CARDOUT_APP_DB_PASSWORD is empty" "$work/init/out" || fail "no message: $(cat "$work/init/out")"
run_init CARDOUT_APP_DB_PASSWORD= && fail "the init script passed on an empty password"

grep -qx 'secrets/' "$root/.dockerignore" || { case_name=dockerignore; fail "secrets/ is in the build context"; }
grep -qx 'compose.override.yaml' "$root/.dockerignore" ||
	{ case_name=dockerignore; fail "compose.override.yaml is in the build context"; }
for pattern in 'cardout-data/' '**/*.dump' '**/.cardout-tmp.*'; do
	grep -qxF "$pattern" "$root/.dockerignore" || { case_name=dockerignore; fail "$pattern is in the build context"; }
done

# Every CARDOUT_* variable the binary reads must reach the container: the names are the string
# literals of cmd/cardout, the keys those of x-cardout's environment in compose.yaml.
case_name=env-passthrough
# Read by the binary and intentionally not passed to the server container:
#   CARDOUT_URL  the server `cardout clone` asks; a client setting the server never reads.
not_passed="CARDOUT_URL"
env_read=$(find "$root/cmd/cardout" -name '*.go' ! -name '*_test.go' -exec grep -ohE '"CARDOUT_[A-Z0-9_]+"' {} + |
	tr -d '"' | sort -u)
env_passed=$(awk '/^x-cardout:/ { on = 1; next } /^[^ #]/ { on = 0 } on && /^  [a-z_]+:/ { env = /^  environment:/ }
	on && env && /^    CARDOUT_[A-Z0-9_]+:/ { print $1, $2 }' "$root/deploy/compose.yaml")
for name in CARDOUT_SECRET CARDOUT_LOG_FORMAT; do
	grep -qx "$name" <<<"$env_read" || fail "$name not found in cmd/cardout: the variable list is not derived"
done
for name in $env_read; do
	case " $not_passed " in *" $name "*) continue ;; esac
	grep -q "^$name: " <<<"$env_passed" || fail "compose.yaml does not pass $name to the container"
done
for name in $not_passed; do
	grep -qx "$name" <<<"$env_read" || fail "$name is no longer read by cmd/cardout: drop it from not_passed"
done
# Each key takes the same-named variable; only the two database settings have a compose default.
while read -r key value; do
	name=${key%:}
	case "$name" in
	CARDOUT_DB_DRIVER) default=sqlite ;;
	CARDOUT_DB_DSN) default=/data/cardout.db ;;
	*) default= ;;
	esac
	want='${'"$name:-$default"'}'
	[ "$value" = "$want" ] || fail "$name is set to $value, want $want"
done <<<"$env_passed"

# .env is read as compose reads it: an unquoted value loses the blanks around it and ends at a
# comment that follows a blank inside it, a quoted one ends at its closing quote. Each form is the
# public URL, which make up prints and compose renders into the command line.
env_forms=('http://a.example # comment' 'http://a.example#fragment' '"http://a.example # kept"'
	'"http://a.example" # comment' "'http://a.example' # comment" "'http://a.example # kept'"
	'http://a.example   ' '  http://a.example' $'http://a.example\t# kept' '"http://a.example"#comment'
	'http://a.example #' '"http://a.example"   ' ' # no comment')
env_wants=('http://a.example' 'http://a.example#fragment' 'http://a.example # kept'
	'http://a.example' 'http://a.example' 'http://a.example # kept'
	'http://a.example' 'http://a.example' $'http://a.example\t# kept' 'http://a.example'
	'http://a.example' 'http://a.example' '# no comment')
for i in "${!env_forms[@]}"; do
	setup "env-file-form-$i"
	printf 'CARDOUT_PUBLIC_URL=%s\n' "${env_forms[$i]}" >"$repo/.env"
	run_up || fail "exit $?: $(cat "$FAKE/out")"
	got=$(sed -n 's/^CardOut is ready at //p' "$FAKE/out")
	[ "$got" = "${env_wants[$i]}" ] || fail "CARDOUT_PUBLIC_URL=${env_forms[$i]} read as \"$got\", want \"${env_wants[$i]}\""
done

# The rendered compose file and the adapted Caddyfile need the real docker (or caddy);
# a copy without .env or compose.override.yaml keeps the local setup out of it.
cfg="$work/cfg"
mkdir -p "$cfg"
cp "$root/deploy/compose.yaml" "$cfg/compose.yaml"
compose_config() {
	env -i PATH="$PATH" HOME="$HOME" DOCKER_CONFIG="${DOCKER_CONFIG:-$HOME/.docker}" "$@" \
		docker compose -f "$cfg/compose.yaml" --profile green --profile pg config --format json
}
proxy_ports() { python3 -c 'import json,sys; print(json.dumps(json.load(sys.stdin)["services"]["proxy"]["ports"]))'; }

if docker compose version >/dev/null 2>&1; then
	case_name=bind-unset
	got=$(compose_config | proxy_ports) || fail "compose config failed"
	[ "$got" = '[{"mode": "ingress", "host_ip": "127.0.0.1", "target": 8080, "published": "8080", "protocol": "tcp"}]' ] ||
		fail "not published on loopback by default: $got"

	# What compose itself makes of the .env forms above, so the expectations there are its own.
	envcfg="$work/envcfg"
	mkdir -p "$envcfg"
	cp "$root/deploy/compose.yaml" "$envcfg/compose.yaml"
	for i in "${!env_forms[@]}"; do
		case_name="env-file-form-$i-compose"
		printf 'CARDOUT_PUBLIC_URL=%s\n' "${env_forms[$i]}" >"$envcfg/.env"
		got=$(env -i PATH="$PATH" HOME="$HOME" DOCKER_CONFIG="${DOCKER_CONFIG:-$HOME/.docker}" \
			docker compose -f "$envcfg/compose.yaml" config --format json | python3 -c '
import json, sys
command = json.load(sys.stdin)["services"]["cardout-blue"]["command"]
print(command[command.index("--public-url") + 1])') || fail "compose config failed"
		[ "$got" = "${env_wants[$i]}" ] ||
			fail "compose reads CARDOUT_PUBLIC_URL=${env_forms[$i]} as \"$got\", the case expects \"${env_wants[$i]}\""
	done

	case_name=bind-set
	got=$(compose_config CARDOUT_HOST_BIND=0.0.0.0 CARDOUT_HOST_PORT=18080 | proxy_ports) ||
		fail "compose config failed"
	[ "$got" = '[{"mode": "ingress", "host_ip": "0.0.0.0", "target": 8080, "published": "18080", "protocol": "tcp"}]' ] ||
		fail "bind not applied: $got"

	# Every service is capped in memory, CPU and processes; the colors and postgres from .env.
	limits() {
		python3 -c '
import json, sys
for name, svc in sorted(json.load(sys.stdin)["services"].items()):
    print(name, svc.get("mem_limit"), svc.get("cpus"), svc.get("pids_limit"))'
	}
	case_name=limits-default
	got=$(compose_config | limits) || fail "compose config failed"
	want="cardout-blue 1073741824 2 512
cardout-green 1073741824 2 512
postgres 1073741824 2 256
proxy 268435456 1 128"
	[ "$got" = "$want" ] || fail "default limits: $got"

	case_name=limits-set
	got=$(compose_config CARDOUT_MEM_LIMIT=2g CARDOUT_CPUS=1.5 CARDOUT_PIDS_LIMIT=300 \
		CARDOUT_PG_MEM_LIMIT=512m CARDOUT_PG_CPUS=0.5 | limits) || fail "compose config failed"
	want="cardout-blue 2147483648 1.5 300
cardout-green 2147483648 1.5 300
postgres 536870912 0.5 256
proxy 268435456 1 128"
	[ "$got" = "$want" ] || fail "limits from the environment: $got"

	case_name=proxy-trusted-env
	got=$(compose_config CARDOUT_PROXY_TRUSTED=10.0.0.0/8 |
		python3 -c 'import json,sys; print(json.load(sys.stdin)["services"]["proxy"]["environment"]["CARDOUT_PROXY_TRUSTED"])') ||
		fail "compose config failed"
	[ "$got" = "10.0.0.0/8" ] || fail "CARDOUT_PROXY_TRUSTED not passed to the proxy: $got"

	# Postgres has no default password: unset it is empty, which the image refuses to start on.
	pg_password() {
		python3 -c 'import json,sys; print(json.load(sys.stdin)["services"]["postgres"]["environment"]["POSTGRES_PASSWORD"])'
	}
	case_name=pg-password-unset
	got=$(compose_config | pg_password) || fail "compose config failed"
	[ -z "$got" ] || fail "postgres gets a default password: $got"
	case_name=pg-password-set
	got=$(compose_config POSTGRES_PASSWORD=s3cret-pass | pg_password) || fail "compose config failed"
	[ "$got" = "s3cret-pass" ] || fail "POSTGRES_PASSWORD not passed to postgres: $got"

	# Postgres mounts the init script that creates the app role, read-only, and gets that
	# role's password; no color does.
	case_name=app-role-wiring
	got=$(compose_config CARDOUT_APP_DB_PASSWORD=app-pass | python3 -c '
import json, sys
services = json.load(sys.stdin)["services"]
pg = services["postgres"]
for v in pg["volumes"]:
    if v["target"] == "/docker-entrypoint-initdb.d":
        print("mount", v["type"], v["source"].split("/deploy/")[-1], v.get("read_only"))
print("postgres", pg["environment"].get("CARDOUT_APP_DB_PASSWORD"))
for color in ("cardout-blue", "cardout-green"):
    print(color, services[color]["environment"].get("CARDOUT_APP_DB_PASSWORD"))') || fail "compose config failed"
	want="mount bind postgres True
postgres app-pass
cardout-blue None
cardout-green None"
	[ "$got" = "$want" ] || fail "init script or its password not wired to postgres alone: $got"

	# The settings compose gives no default reach both colors as set, and empty (which the
	# server reads as unset, so its own default applies) when .env leaves them out.
	settings="CARDOUT_ADMINS=octocat,hubot CARDOUT_RATE_LIMIT_TOKEN=900 CARDOUT_RATE_LIMIT_WORKSPACE=4000
		CARDOUT_RATE_LIMIT_IP=0 CARDOUT_WORKSPACES_PER_USER=5 CARDOUT_GIT_HOSTS=github.com,git.example.com
		CARDOUT_GRACE_DAYS=7 CARDOUT_LOG_FORMAT=json CARDOUT_GITHUB_URL=https://ghe.example.com
		CARDOUT_GITHUB_API_URL=https://ghe.example.com/api/v3 CARDOUT_ALERT_SLACK_WEBHOOK=https://hooks.slack.example/services/T0/B0/x
		CARDOUT_ALERT_TELEGRAM_TOKEN=123456:abc CARDOUT_ALERT_TELEGRAM_CHAT=@ops CARDOUT_REPO_REVIEW=1"
	color_env() {
		python3 -c '
import json, sys
services = json.load(sys.stdin)["services"]
for arg in sys.argv[1:]:
    name = arg.split("=", 1)[0]
    for color in ("cardout-blue", "cardout-green"):
        print(color, name + "=" + str(services[color]["environment"].get(name)))' "$@"
	}
	case_name=env-passthrough-set
	# shellcheck disable=SC2086 # one word per setting
	got=$(compose_config $settings | color_env $settings) || fail "compose config failed"
	want=$(for s in $settings; do printf '%s\n' "cardout-blue $s" "cardout-green $s"; done)
	[ "$got" = "$want" ] || fail "settings not passed to the container: $got"

	case_name=env-passthrough-unset
	# shellcheck disable=SC2086
	got=$(compose_config | color_env $settings) || fail "compose config failed"
	want=$(for s in $settings; do printf '%s\n' "cardout-blue ${s%%=*}=" "cardout-green ${s%%=*}="; done)
	[ "$got" = "$want" ] || fail "an unset setting is not empty in the container: $got"

	case_name=log-caps
	got=$(compose_config | python3 -c '
import json, sys
for name, svc in sorted(json.load(sys.stdin)["services"].items()):
    log = svc.get("logging") or {}
    opts = log.get("options") or {}
    if log.get("driver") != "json-file" or not opts.get("max-size") or not opts.get("max-file"):
        print(name)') || fail "compose config failed"
	[ -z "$got" ] || fail "no json-file log rotation on: $got"
else
	echo "compose_test: docker compose not found, skipping the rendered compose checks" >&2
fi

# The active check tolerates a slow probe: the four values are the ones the switch is timed on.
case_name=caddy-health
for line in "health_interval 500ms" "health_timeout 2s" "health_fails 3" "health_passes 1" \
	"max_fails 1" "fail_duration 1s"; do
	grep -qE "^[[:space:]]*$line\$" "$root/deploy/caddy/Caddyfile" || fail "Caddyfile lacks: $line"
done

caddy_image=$(sed -n 's/^ *image: \(caddy:.*\)$/\1/p' "$root/deploy/compose.yaml")
caddy_adapt() {
	if command -v caddy >/dev/null 2>&1; then
		env -i PATH="$PATH" "$@" caddy adapt --config "$root/deploy/caddy/Caddyfile" --adapter caddyfile 2>/dev/null
	else
		local e args=()
		for e in "$@"; do args+=(-e "$e"); done
		docker run --rm ${args[@]+"${args[@]}"} -v "$root/deploy/caddy/Caddyfile:/etc/caddy/Caddyfile:ro" "$caddy_image" \
			caddy adapt --config /etc/caddy/Caddyfile --adapter caddyfile 2>/dev/null
	fi
}
# trust prints the server's trusted ranges and whether it reads X-Forwarded-For strictly, then
# the request headers the proxy sets with their values.
trust() {
	python3 -c '
import json, sys
srv = json.load(sys.stdin)["apps"]["http"]["servers"]["srv0"]
print(json.dumps(srv.get("trusted_proxies", {}).get("ranges", [])), bool(srv.get("trusted_proxies_strict")))
proxy = srv["routes"][0]["handle"][0]
print(json.dumps(proxy.get("headers", {}).get("request", {}).get("set", {}), sort_keys=True))'
}
headers='{"Host": ["{http.request.hostport}"], "X-Forwarded-For": ["{http.vars.client_ip}"]}'

if command -v caddy >/dev/null 2>&1 || docker info >/dev/null 2>&1; then
	case_name=trust-unset
	got=$(caddy_adapt | trust) || fail "caddy adapt failed"
	[ "$got" = "[] True"$'\n'"$headers" ] ||
		fail "unset CARDOUT_PROXY_TRUSTED trusts a peer or does not forward the peer alone: $got"

	case_name=trust-set
	got=$(caddy_adapt "CARDOUT_PROXY_TRUSTED=10.0.0.0/8 192.168.1.5/32" | trust) || fail "caddy adapt failed"
	[ "$got" = '["10.0.0.0/8", "192.168.1.5/32"] True'$'\n'"$headers" ] ||
		fail "trusted ranges not applied, or X-Forwarded-For not the client alone: $got"
else
	echo "compose_test: neither caddy nor docker found, skipping the Caddyfile checks" >&2
fi

if [ "$failures" -ne 0 ]; then
	echo "compose_test: $failures failure(s)" >&2
	exit 1
fi
echo "compose_test: ok"

#!/bin/bash
# make up / make down / make rollback / make export / make import / make backup / make restore,
# and put-back, which undoes the commands make restore prints to set a database aside.
# The idle color does not listen on 8080 until it holds the leader lock.
# A failed new color is removed, the schema it migrated is rolled back, and the previous
# color is started again.
set -euo pipefail

cd "$(cd "$(dirname "$0")" && pwd)/.."
. deploy/lib.sh

# shared is the parent compose file that includes CardOut beside other services, from
# CARDOUT_COMPOSE_FILE, or empty when CardOut is a project of its own. orphans is the flag that
# removes what the compose files no longer define: never in a project others share.
shared=$(env_file_value CARDOUT_COMPOSE_FILE)
orphans=--remove-orphans
if [ -n "$shared" ]; then
	orphans=""
fi

# dc is docker compose on deploy/compose.yaml with the repository root as its project
# directory, so .env, the project name and the volumes are the root's; the root's
# compose.override.yaml is added as compose itself would. `deploy/compose.sh dc ARGS...`
# runs it for a command the targets above do not cover.
# In shared mode it is docker compose on the parent file, from its directory, as typed there by
# hand: the same project, where no service is taken for an orphan.
dc() {
	if [ -n "$shared" ]; then
		(
			cd "$(dirname "$shared")" || exit 1
			COMPOSE_REMOVE_ORPHANS=0 COMPOSE_IGNORE_ORPHANS=1 \
				docker compose -f "$shared" --profile cardout "$@"
		)
		return
	fi
	local files=(-f deploy/compose.yaml)
	if [ -f compose.override.yaml ]; then
		files+=(-f compose.override.yaml)
	fi
	docker compose --project-directory . "${files[@]}" "$@"
}

if ! command -v docker >/dev/null 2>&1; then
	echo "make: docker is required" >&2
	exit 1
fi
if ! command -v curl >/dev/null 2>&1; then
	echo "make: curl is required" >&2
	exit 1
fi

# check_shared stops every command in shared mode on a setting compose and this script would
# read differently, or that shared mode does not support, before anything is changed.
check_shared() {
	local env keys
	case "$shared" in
	/*) ;;
	*)
		echo "make: CARDOUT_COMPOSE_FILE must be an absolute path; nothing was changed" >&2
		exit 1
		;;
	esac
	if [ ! -f "$shared" ]; then
		echo "make: CARDOUT_COMPOSE_FILE names $shared, which is not a file; nothing was changed" >&2
		exit 1
	fi
	# compose puts this .env over the one CardOut is included with, which is all this script reads.
	env=$(dirname "$shared")/.env
	if [ -f "$env" ]; then
		if [ "$env" -ef .env ]; then
			echo "make: $env is CardOut's own .env, so the parent file CARDOUT_COMPOSE_FILE names must be in another directory; nothing was changed" >&2
			exit 1
		fi
		# compose skips a byte order mark, so a key after one counts
		keys=$(LC_ALL=C sed -nE -e $'1s/^\xef\xbb\xbf//' -e 's/^[[:space:]]*(export[[:space:]]+)?(CARDOUT_[A-Za-z0-9_]*)[[:space:]]*[=:].*/\2/p' "$env" |
			sort -u | tr '\n' ' ')
		if [ -n "$keys" ]; then
			echo "make: $env sets ${keys% }, which would win over $PWD/.env; move it there; nothing was changed" >&2
			exit 1
		fi
	fi
	if [ "$(db_driver)" != "sqlite" ]; then
		echo "make: CARDOUT_COMPOSE_FILE supports SQLite only, so CARDOUT_DB_DRIVER must be sqlite or unset; nothing was changed" >&2
		exit 1
	fi
}
if [ -n "$shared" ]; then
	check_shared
fi

# check_network stops $1 in shared mode when CardOut's network exists with another subnet or
# gateway than the settings name. compose run and up would replace it: they detach the running
# containers, then fail on a service of the parent that was never attached, and nothing serves.
# The defaults are those of compose.shared.yaml.
check_network() {
	if [ -z "$shared" ]; then
		return 0
	fi
	local project have subnet gateway
	if ! project=$(dc config | sed -n 's/^name: //p') || [ -z "$project" ]; then
		echo "$1: could not read $shared; nothing was changed" >&2
		exit 1
	fi
	project=${project//\"/}
	have=$(docker network inspect "${project}_cardout" \
		--format '{{range .IPAM.Config}}{{.Subnet}} {{.Gateway}}{{end}}' 2>/dev/null) || return 0
	subnet=$(compose_value CARDOUT_SUBNET)
	gateway=$(compose_value CARDOUT_GATEWAY)
	if [ "$have" = "${subnet:-172.31.250.0/28} ${gateway:-172.31.250.1}" ]; then
		return 0
	fi
	cat >&2 <<MSG
$1: the network ${project}_cardout has the subnet and gateway $have, not those of CARDOUT_SUBNET and CARDOUT_GATEWAY; nothing was changed
$1: to apply the settings, run make down, docker network rm ${project}_cardout, and make up
MSG
	exit 1
}

# try_lock takes the lock on descriptor 9, and fails with 1 when another process holds it and
# with another status when it cannot lock here. macOS has perl but no flock.
try_lock() {
	if command -v flock >/dev/null 2>&1; then
		flock -n 9
	else
		perl -MFcntl=:flock -MErrno=EWOULDBLOCK -e \
			'open(my $f, "<&=", 9) or exit 2; flock($f, LOCK_EX | LOCK_NB) or exit($! == EWOULDBLOCK ? 1 : 2)'
	fi 2>/dev/null
}

# take_lock keeps a backup and make up, rollback, restore or put-back from running together: the
# dump holds locks that a migration would wait for with CardOut stopped. $1 is the command, for
# the message, and $2 how many times to ask again, 5 seconds apart, while another holds it. The
# lock is the kernel's, on the open repository root: it leaves no file, and ends with this
# process and the docker commands it started, however they end.
take_lock() {
	local tries=${2:-0} rc
	exec 9<.
	while :; do
		rc=0
		try_lock || rc=$?
		case "$rc" in
		0) return 0 ;;
		1) ;;
		*)
			echo "$1: warning: could not lock $PWD, so a backup running at the same time is not noticed" >&2
			return 0
			;;
		esac
		if [ "$tries" -le 0 ]; then
			echo "$1: a backup is running, or another make up, rollback or restore; nothing was changed, run this again once it is done" >&2
			exit 1
		fi
		if [ "$tries" -eq "${2:-0}" ]; then
			echo "$1: waiting for a running make up, rollback, restore or backup to finish" >&2
		fi
		tries=$((tries - 1))
		sleep 5
	done
}

host_port() {
	local port
	port=$(env_file_value CARDOUT_HOST_PORT)
	if [ -z "$port" ]; then
		port=8080
	fi
	printf '%s' "$port"
}

# public_url is where a browser on this host reaches CardOut: CARDOUT_PUBLIC_URL,
# or localhost on the published host port.
public_url() {
	local url
	url=$(env_file_value CARDOUT_PUBLIC_URL)
	if [ -z "$url" ]; then
		url=http://localhost:$(host_port)
	fi
	printf '%s' "$url"
}

# host_bind is the address compose publishes on, or nothing for its loopback default.
host_bind() {
	compose_value CARDOUT_HOST_BIND
}

# public_loopback passes when the public URL's host is this host's loopback: localhost, a
# name under .localhost, 127.0.0.0/8 or ::1.
public_loopback() {
	local host
	host=$(public_url | tr '[:upper:]' '[:lower:]')
	host=${host#*://}
	host=${host%%[/?#]*}
	host=${host##*@}
	case "$host" in
	\[*)
		host=${host#\[}
		host=${host%%\]*}
		;;
	*) host=${host%%:*} ;;
	esac
	case "$host" in
	localhost | *.localhost | ::1) return 0 ;;
	127.*[!0-9.]*) return 1 ;;
	127.*) return 0 ;;
	esac
	return 1
}

# warn_bind says when the public URL is on another host while compose publishes on loopback
# only: make up would report ready, and nothing outside this host could reach it.
warn_bind() {
	if [ -z "$(host_bind)" ] && ! public_loopback; then
		echo "make up: warning: published on 127.0.0.1 only; set CARDOUT_HOST_BIND to the address your proxy or clients reach" >&2
	fi
}

# ready_url is the proxy's /readyz on the published address: CARDOUT_HOST_BIND, or
# loopback, where compose publishes by default.
ready_url() {
	local host
	host=$(host_bind)
	case "$host" in
	"") host=127.0.0.1 ;;
	\[*) ;;
	*:*) host="[$host]" ;;
	esac
	printf 'http://%s:%s/readyz' "$host" "$(host_port)"
}

# check_pg_password stops make $1 before anything is built or started when the pg profile
# would run on a missing or placeholder password. compose.yaml gives postgres no default
# password and the image refuses an empty one, so a missing password always stops it;
# CARDOUT_ALLOW_WEAK_PG_PASSWORD=1 lets the placeholder through, with a warning, for a
# local development database.
check_pg_password() {
	if [ "$(db_driver)" != "postgres" ]; then
		return 0
	fi
	local password
	password=$(env_file_value POSTGRES_PASSWORD)
	case "$password" in
	"" | change-me) ;;
	*) return 0 ;;
	esac
	if [ -n "$password" ] && [ "$(env_file_value CARDOUT_ALLOW_WEAK_PG_PASSWORD)" = "1" ]; then
		echo "make $1: warning: POSTGRES_PASSWORD is the placeholder change-me; starting anyway because CARDOUT_ALLOW_WEAK_PG_PASSWORD=1 (local development only)" >&2
		return 0
	fi
	local dsn="CARDOUT_DB_DSN as cardout_app takes CARDOUT_APP_DB_PASSWORD instead"
	if [ "$(db_user)" = "cardout" ]; then
		dsn="use the same password in CARDOUT_DB_DSN"
	fi
	cat >&2 <<MSG
make $1: POSTGRES_PASSWORD is unset or the placeholder change-me, so nothing was started.
make $1: set POSTGRES_PASSWORD=<password> in .env; $dsn.
make $1: on a pg-data-19 volume that already exists, also run ALTER ROLE cardout PASSWORD '<password>' in psql.
make $1: for a local development database only, CARDOUT_ALLOW_WEAK_PG_PASSWORD=1 starts on change-me anyway.
MSG
	exit 1
}

# cpus_over passes when the cpus value $1 is more than the whole number $2. A value that is
# not a number is left for compose to refuse.
cpus_over() {
	local whole=${1%%.*} frac=""
	case "$1" in
	*.*) frac=${1#*.} ;;
	esac
	case "$whole$frac" in
	"" | *[!0-9]*) return 1 ;;
	esac
	whole=$((10#${whole:-0}))
	if [ "$whole" -ne "$2" ]; then
		[ "$whole" -gt "$2" ]
		return
	fi
	case "$frac" in
	*[1-9]*) return 0 ;;
	esac
	return 1
}

# check_cpus stops make up before anything is built or changed when a container is given
# more CPUs than the host has, which Docker refuses to create. compose.yaml gives each color
# and postgres 2. A CPU count Docker does not report skips the check.
check_cpus() {
	local host cpus names=""
	host=$(docker info --format '{{.NCPU}}' 2>/dev/null || true)
	case "$host" in
	"" | *[!0-9]*) return 0 ;;
	esac
	host=$((10#$host))
	if [ "$host" -lt 1 ]; then
		return 0
	fi
	cpus=$(env_file_value CARDOUT_CPUS)
	if cpus_over "${cpus:-2}" "$host"; then
		names=CARDOUT_CPUS
	fi
	if [ "$(db_driver)" = "postgres" ]; then
		cpus=$(env_file_value CARDOUT_PG_CPUS)
		if cpus_over "${cpus:-2}" "$host"; then
			names=${names:+$names and }CARDOUT_PG_CPUS
		fi
	fi
	if [ -n "$names" ]; then
		echo "make up: this host has $host CPUs; set $names to $host or less in .env" >&2
		exit 1
	fi
}

# warn_modes names each of .env and the files in secrets/ that its group or others may read. In
# shared mode the group may read .env: whoever runs compose on the parent file has to.
warn_modes() {
	local file mode
	for file in .env secrets/* secrets/.[!.]*; do
		if [ ! -f "$file" ]; then
			continue
		fi
		# ls prints the mode alike on GNU and BSD, which stat does not; -L reads a link's target.
		mode=$(ls -ldL "$file" 2>/dev/null || true)
		if [ -n "$shared" ] && [ "$file" = .env ]; then
			case "$mode" in
			???????r*)
				echo "make up: warning: $file is readable by other users; chmod 640 $file" >&2
				;;
			esac
			continue
		fi
		case "$mode" in
		????r* | ???????r*)
			echo "make up: warning: $file is readable by other users; chmod 600 $file" >&2
			;;
		esac
	done
}

# ready_tries prints how many half-second probes the color being started gets to answer
# /readyz: CARDOUT_READY_WAIT seconds, or 60. $1 is the make target, for the message.
ready_tries() {
	local wait
	wait=$(env_file_value CARDOUT_READY_WAIT)
	case "$wait" in
	"") wait=60 ;;
	*[!0-9]*) wait=0 ;;
	*) wait=$((10#$wait)) ;;
	esac
	if [ "$wait" -lt 1 ]; then
		echo "make $1: CARDOUT_READY_WAIT must be a whole number of seconds, 1 or more; nothing was changed" >&2
		return 1
	fi
	printf '%s' "$((wait * 2))"
}
ready_wait=""

# wait_tries prints the larger of $1 probes and the CARDOUT_READY_WAIT probes, for a wait
# with a fixed floor.
wait_tries() {
	if [ "${ready_wait:-0}" -gt "$1" ]; then
		printf '%s' "$ready_wait"
	else
		printf '%s' "$1"
	fi
}

# Work an interrupted or failed run must undo: a temp file to remove, a color to drop,
# the schema version to migrate back to, a stopped container to start again and the color
# it is, whose /readyz is then awaited; a PostgreSQL restore to report on; and the image a make rollback that has begun to
# change things was going back to, so one cut short says how to finish.
cleanup_tmp=""
cleanup_restore=""
cleanup_drop=""
cleanup_schema=""
cleanup_start=""
cleanup_old=""
cleanup_rollback=""

on_exit() {
	local rc=$?
	trap - EXIT
	trap '' INT TERM
	if [ -n "$cleanup_rollback" ]; then
		echo "make rollback: stopped part-way; run make rollback CONFIRM=$cleanup_rollback again" >&2
		if [ "$rc" -eq 0 ]; then
			rc=1
		fi
	fi
	if [ -n "$cleanup_tmp" ]; then
		rm -f "$cleanup_tmp"
	fi
	if [ -n "$cleanup_restore" ]; then
		echo "make restore: interrupted; it is one transaction, so the database is either still empty or fully restored: run it again, and it refuses a database that is restored" >&2
	fi
	if [ -n "$cleanup_drop" ]; then
		if [ -n "$cleanup_old" ]; then
			echo "make up: rollback: removing the new version ($cleanup_drop)" >&2
		fi
		drop_color "$cleanup_drop"
	fi
	if [ -n "$cleanup_schema" ] && ! rollback_schema "$cleanup_schema"; then
		rollback_manual "$cleanup_schema" "$cleanup_start"
		exit 1
	fi
	if [ -n "$cleanup_old" ]; then
		echo "make up: rollback: starting the previous version ($cleanup_old)" >&2
	fi
	if [ -n "$cleanup_start" ] && ! start_id "$cleanup_start"; then
		echo "make: could not start the previous version again; run docker start $cleanup_start" >&2
		if [ "$rc" -eq 0 ]; then
			rc=1
		fi
	elif [ -n "$cleanup_old" ]; then
		if wait_exec "$cleanup_old" 8080 /readyz '"status":"ready"' "$(wait_tries 120)"; then
			echo "make up: rollback: the previous version ($cleanup_old) is ready again" >&2
		else
			echo "make up: rollback: the previous version ($cleanup_old) did not become ready; see Rollback in docs/modes.md" >&2
			rc=1
		fi
	fi
	exit "$rc"
}
trap on_exit EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# schema_version prints the schema version the database is at, read by the newly built image
# without migrating or locking it, so it can run while the previous version serves.
schema_version() {
	local v
	v=$(compose run --rm --no-deps --pull never -T cardout-blue migrate version) || return 1
	case "$v" in
	"" | *[!0-9]*) return 1 ;;
	esac
	printf '%s' "$v"
}

# rollback_schema migrates the schema the new version moved forward back to want, with the
# newly built image: only it holds the down migrations of the versions it added.
rollback_schema() {
	local want=$1 have
	if ! have=$(schema_version); then
		echo "make up: rollback: could not read the schema version" >&2
		return 1
	fi
	if [ "$have" -le "$want" ]; then
		echo "make up: rollback: the schema is still at version $have; nothing to migrate back" >&2
		return 0
	fi
	echo "make up: rollback: migrating the schema down from version $have to $want" >&2
	if ! compose run --rm --no-deps --pull never -T cardout-blue migrate down-to "$want"; then
		echo "make up: rollback: migrate down-to $want failed" >&2
		return 1
	fi
	echo "make up: rollback: the schema is back at version $want" >&2
}

# rollback_manual tells how to finish a rollback by hand; the previous version stays stopped,
# since it is not ready on a newer schema.
rollback_manual() {
	local want=$1 id=$2
	{
		echo "make up: rollback failed; the previous version is stopped and nothing serves. To finish by hand:"
		echo "  1. deploy/compose.sh dc run --rm --no-deps -T cardout-blue migrate down-to $want </dev/null"
		echo "     (on SQLite, if that fails: deploy/compose.sh dc run --rm --no-deps cardout-blue restore --file /data/snapshots/<newest>.db)"
		echo "  2. docker start $id"
		echo "See Rollback in docs/modes.md."
	} >&2
}

# snapshot_keep is how many pre-migrate snapshots make up keeps: CARDOUT_SNAPSHOT_KEEP, or 5.
snapshot_keep() {
	local keep
	keep=$(env_file_value CARDOUT_SNAPSHOT_KEEP)
	if [ -z "$keep" ]; then
		keep=5
	fi
	printf '%s' "$keep"
}

# db_host prints the host CARDOUT_DB_DSN names, from a URL or a keyword/value string.
db_host() {
	local dsn host
	dsn=$(compose_value CARDOUT_DB_DSN)
	case "$dsn" in
	*://*)
		host=${dsn#*://}
		host=${host%%[/?]*}
		host=${host##*@}
		case "$host" in
		\[*)
			host=${host#\[}
			host=${host%%\]*}
			;;
		*) host=${host%%:*} ;;
		esac
		;;
	*)
		host=$(printf '%s\n' "$dsn" | tr ' ' '\n' | sed -n 's/^host=//p' | tail -n 1)
		host=${host#[\'\"]}
		host=${host%[\'\"]}
		;;
	esac
	printf '%s' "$host"
}

# db_user prints the user CARDOUT_DB_DSN connects as, from a URL or a keyword/value string.
db_user() {
	local dsn user=""
	dsn=$(compose_value CARDOUT_DB_DSN)
	case "$dsn" in
	*://*)
		dsn=${dsn#*://}
		dsn=${dsn%%[/?]*}
		case "$dsn" in
		*@*)
			user=${dsn%@*}
			user=${user%%:*}
			;;
		esac
		;;
	*)
		user=$(printf '%s\n' "$dsn" | tr ' ' '\n' | sed -n 's/^user=//p' | tail -n 1)
		user=${user#[\'\"]}
		user=${user%[\'\"]}
		;;
	esac
	printf '%s' "$user"
}

# db_name prints the database CARDOUT_DB_DSN connects to, from a URL or a keyword/value string.
# Without one the server takes the database named like the user, as PostgreSQL does.
db_name() {
	local dsn name="" query
	dsn=$(compose_value CARDOUT_DB_DSN)
	case "$dsn" in
	*://*)
		dsn=${dsn#*://}
		case "${dsn%%\?*}" in
		*/*)
			name=${dsn%%\?*}
			name=${name#*/}
			;;
		esac
		case "$dsn" in
		*\?*)
			query=$(printf '%s\n' "${dsn#*\?}" | tr '&' '\n' | sed -nE 's/^(dbname|database)=//p' | tail -n 1)
			name=${query:-$name}
			;;
		esac
		;;
	*)
		name=$(printf '%s\n' "$dsn" | sed -E 's/[[:space:]]*=[[:space:]]*/=/g' | tr '[:space:]' '\n' |
			sed -nE 's/^(dbname|database)=//p' | tail -n 1)
		name=${name#[\'\"]}
		name=${name%[\'\"]}
		;;
	esac
	if [ -z "$name" ]; then
		name=$(db_user)
	fi
	printf '%s' "$name"
}

# check_db_name stops make $1 when CardOut runs on another database of the compose PostgreSQL
# than cardout, the one these scripts dump and restore: they would work on the wrong one. $2 and $3
# are what the operator can do instead, up to the database's name and after it.
check_db_name() {
	local name
	name=$(db_name)
	if [ "$name" = "cardout" ]; then
		return 0
	fi
	echo "make $1: CARDOUT_DB_DSN connects to the database \"$name\", and only cardout is dumped and restored here; nothing was changed" >&2
	echo "make $1: $2$(printf '%q' "$name")$3" >&2
	exit 1
}

# service_mode passes when the colors run in service mode, which compose.yaml takes from
# CARDOUT_MODE.
service_mode() {
	[ "$(compose_value CARDOUT_MODE)" = "service" ]
}

# check_pg_role stops make $1 before anything is built or started when the compose PostgreSQL
# would not get the role CardOut is meant to connect as, or service mode would run on the
# wrong one. The postgres container creates cardout_app with CARDOUT_APP_DB_PASSWORD when it
# sets up a new volume, and only then, so a missing or placeholder password stops whatever
# CARDOUT_DB_DSN connects as. In service mode the superuser cardout stops too: it skips the
# row-level security between workspaces, which the server refuses, but only once it is built;
# CARDOUT_ALLOW_RLS_BYPASS=1 lets it through, as it does in the server. A database on another
# host is left to the server's own check.
check_pg_role() {
	if [ "$(db_driver)" != "postgres" ] || [ "$(db_host)" != "postgres" ]; then
		return 0
	fi
	case "$(compose_value CARDOUT_APP_DB_PASSWORD)" in
	"" | change-me)
		cat >&2 <<MSG
make $1: CARDOUT_APP_DB_PASSWORD is unset or the placeholder change-me, so nothing was started.
make $1: the postgres container creates the role cardout_app with it when it sets up a new volume, and only then.
make $1: set CARDOUT_APP_DB_PASSWORD=<password> in .env; to connect as cardout_app, use the same password in CARDOUT_DB_DSN.
MSG
		exit 1
		;;
	esac
	if service_mode && [ "$(db_user)" = "cardout" ] && [ "$(compose_value CARDOUT_ALLOW_RLS_BYPASS)" != "1" ]; then
		cat >&2 <<MSG
make $1: CARDOUT_MODE=service would connect to PostgreSQL as cardout, a superuser that skips the row-level security between workspaces, so nothing was started.
make $1: connect as cardout_app instead: use cardout_app and the password in CARDOUT_APP_DB_PASSWORD in CARDOUT_DB_DSN.
make $1: CARDOUT_ALLOW_RLS_BYPASS=1 starts on the superuser anyway.
MSG
		exit 1
	fi
}

# check_pg_name stops make up before anything is built or started when its pre-upgrade dump
# would be of another database than the one CardOut runs on.
check_pg_name() {
	if [ "$(db_driver)" = "postgres" ] && [ "$(db_host)" = "postgres" ]; then
		check_db_name up "name cardout in CARDOUT_DB_DSN; data already in " " must be moved there first with pg_dump and pg_restore"
	fi
}

# check_admins stops make up before anything is built or started when service mode would
# review each new repository with no one to approve it: CARDOUT_REPO_REVIEW is on there unless
# it is 0, and CARDOUT_ADMINS, a comma-separated list, names no login. The server refuses to
# start on that, but only once it is built; a CARDOUT_REPO_REVIEW that is neither 1 nor 0 is
# left for it to refuse.
check_admins() {
	if ! service_mode; then
		return 0
	fi
	case "$(compose_value CARDOUT_REPO_REVIEW)" in
	"" | 1) ;;
	*) return 0 ;;
	esac
	local admins
	admins=$(compose_value CARDOUT_ADMINS)
	if [ -n "${admins//[,[:space:]]/}" ]; then
		return 0
	fi
	cat >&2 <<'MSG'
make up: repository review is on but CARDOUT_ADMINS is empty: no one could approve a repository, so nothing was started.
make up: set CARDOUT_ADMINS=<login> or CARDOUT_REPO_REVIEW=0 in .env.
MSG
	exit 1
}

# host_dir prints the host directory the setting $1 names, or the default $2, and creates
# it for this user alone when it is missing.
host_dir() {
	local dir
	dir=$(env_file_value "$1")
	if [ -z "$dir" ]; then
		dir=$2
	fi
	if [ ! -d "$dir" ]; then
		(umask 077 && mkdir -p "$dir") || return 1
	fi
	printf '%s' "$dir"
}

# valid_image passes when $1 is a tag make up builds: cardout:<commit>, cardout:<commit>-dirty
# or cardout:dev. Nothing else read from the rollback record reaches a docker command.
valid_image() {
	local tag
	case "$1" in
	cardout:dev) return 0 ;;
	cardout:*) tag=${1#cardout:} ;;
	*) return 1 ;;
	esac
	tag=${tag%-dirty}
	case "$tag" in
	"" | *[!0-9a-f]*) return 1 ;;
	esac
	return 0
}

# build_version and build_commit name the build: the git description and the short commit,
# each marked -dirty on uncommitted changes, or dev where git cannot tell.
build_version() {
	git describe --tags --always --dirty 2>/dev/null || echo dev
}

build_commit() {
	local commit
	if ! commit=$(git rev-parse --short HEAD 2>/dev/null); then
		printf dev
		return 0
	fi
	if ! git diff --quiet HEAD -- 2>/dev/null; then
		commit+=-dirty
	fi
	printf '%s' "$commit"
}

# require_own_db stops make $1 on a database that is neither the SQLite file nor cardout in the
# compose PostgreSQL: one on another host is its operator's to back up and restore.
require_own_db() {
	case "$(db_driver)" in
	sqlite) return 0 ;;
	postgres)
		if [ "$(db_host)" = "postgres" ]; then
			if [ "$1" = "backup" ]; then
				check_db_name backup "dump it with: deploy/compose.sh dc --profile pg exec -T postgres pg_dump -U cardout -d " " -Fc >FILE"
			else
				check_db_name restore "restore into it with: deploy/compose.sh dc --profile pg exec -T postgres pg_restore -U $(printf '%q' "$(db_user)") --no-owner -d " " --single-transaction <FILE"
			fi
			return 0
		fi
		echo "make $1: CARDOUT_DB_DSN names an external database; back it up with pg_dump and restore it with pg_restore" >&2
		;;
	*) echo "make $1: CARDOUT_DB_DRIVER must be sqlite or postgres" >&2 ;;
	esac
	exit 1
}

# caddyfile_sum labels the proxy, so compose recreates it when the Caddyfile changes.
# A bind-mounted file that changes is not a config change compose can see.
caddyfile_sum() {
	cksum <deploy/caddy/Caddyfile | cut -d' ' -f1
}

compose() {
	local profiles=(--profile green)
	if [ "$(db_driver)" = "postgres" ]; then
		profiles+=(--profile pg)
	fi
	CARDOUT_CADDYFILE_SUM=$(caddyfile_sum) dc "${profiles[@]}" "$@"
}

running_service() {
	local svc=$1
	local list
	list=$(compose ps --status running --services 2>/dev/null || true)
	printf '%s\n' "$list" | grep -qx -- "$svc"
}

container_id() {
	local svc=$1
	compose ps -q "$svc" | head -n 1
}

# probe reads a URL inside the container. Empty or a non-matching body is failure.
probe() {
	local svc=$1 port=$2 path=$3 needle=$4
	local body
	body=$(compose exec -T "$svc" wget -qO- "http://127.0.0.1:${port}${path}" 2>/dev/null || true)
	case "$body" in
	*"$needle"*) return 0 ;;
	esac
	return 1
}

wait_exec() {
	local svc=$1 port=$2 path=$3 needle=$4 tries=$5
	local i=0
	while [ "$i" -lt "$tries" ]; do
		if probe "$svc" "$port" "$path" "$needle"; then
			return 0
		fi
		i=$((i + 1))
		sleep 0.5
	done
	return 1
}

wait_url() {
	local url=$1 tries=$2
	local i=0
	while [ "$i" -lt "$tries" ]; do
		# Host is the port inside the container. Caddy forwards it, and the server allows it.
		# -s without -S: a refused or reset connection while the proxy starts is expected.
		if curl -fs --max-time 2 -o /dev/null -H "Host: 127.0.0.1:8080" "$url"; then
			return 0
		fi
		i=$((i + 1))
		sleep 0.5
	done
	return 1
}

color_ready() {
	probe "$1" 8080 /readyz '"status":"ready"'
}

drop_color() {
	local svc=$1
	compose stop -t 20 "$svc" >/dev/null 2>&1 || true
	compose rm -f "$svc" >/dev/null 2>&1 || true
}

hold_restart() {
	local id=$1
	if [ -z "$id" ]; then
		return 0
	fi
	docker update --restart=unless-stopped "$id" >/dev/null
}

start_id() {
	local id=$1
	if [ -z "$id" ]; then
		return 0
	fi
	docker start "$id" >/dev/null || return 1
	hold_restart "$id"
}

fail_health() {
	echo "make up: new version failed its healthcheck; the running version was left in place" >&2
	drop_color "$1"
	exit 1
}

# fail_ready leaves dropping the new color, rolling the schema back and starting the old
# color to on_exit.
fail_ready() {
	echo "make up: new version did not become ready; rolling back to the previous version" >&2
	exit 1
}

switch_to() {
	local old=$1 new=$2
	local old_id schema
	old_id=$(container_id "$old")
	if ! schema=$(schema_version); then
		echo "make up: could not read the schema version; the running version was left in place" >&2
		exit 1
	fi
	compose up -d --no-build ${orphans:+"$orphans"} proxy >/dev/null
	# The service restart policy is no, so a color that exits is not started again.
	compose up -d --no-build --no-deps --force-recreate "$new" >/dev/null
	local id
	id=$(container_id "$new")
	if [ -z "$id" ]; then
		echo "make up: $new did not start" >&2
		exit 1
	fi
	if ! wait_exec "$new" 8081 /healthz '"status":"ok"' "$(wait_tries 60)"; then
		fail_health "$new"
	fi
	cleanup_drop=$new
	cleanup_schema=$schema
	cleanup_start=$old_id
	cleanup_old=$old
	compose stop -t 20 "$old" >/dev/null
	if ! wait_exec "$new" 8080 /readyz '"status":"ready"' "$ready_wait"; then
		fail_ready
	fi
	if ! wait_url "$(ready_url)" 60; then
		fail_ready
	fi
	cleanup_drop=""
	cleanup_schema=""
	cleanup_start=""
	cleanup_old=""
	hold_restart "$id"
}

fresh_blue() {
	local services=(proxy cardout-blue)
	if [ "$(db_driver)" = "postgres" ]; then
		services=(postgres proxy cardout-blue)
	fi
	# --remove-orphans drops the single cardout service of the old compose file, which
	# would otherwise keep host port 8080 and stop the proxy from starting.
	compose up -d --no-build ${orphans:+"$orphans"} "${services[@]}"
	if ! wait_url "$(ready_url)" "$ready_wait"; then
		echo "make up: CardOut did not become ready" >&2
		exit 1
	fi
	hold_restart "$(container_id cardout-blue)"
}

active_color() {
	if running_service cardout-blue && color_ready cardout-blue; then
		printf '%s\n' cardout-blue
		return 0
	fi
	if running_service cardout-green && color_ready cardout-green; then
		printf '%s\n' cardout-green
		return 0
	fi
	return 1
}

# start_pg starts the compose PostgreSQL alone and waits until it accepts connections over
# TCP, as CardOut reaches it; the socket the image's healthcheck probes also answers while
# a new data directory is still being set up. $1 is the make target and $2 what a failure
# leaves, for the message.
start_pg() {
	if ! compose up -d --no-build postgres >/dev/null; then
		echo "make $1: could not start PostgreSQL; $2" >&2
		exit 1
	fi
	local i=0
	while [ "$i" -lt "$ready_wait" ]; do
		if compose exec -T postgres pg_isready -q -h 127.0.0.1 -U cardout -d cardout >/dev/null 2>&1; then
			return 0
		fi
		i=$((i + 1))
		sleep 0.5
	done
	echo "make $1: PostgreSQL did not become ready; $2" >&2
	exit 1
}

# dump_pg writes an archive of the compose PostgreSQL to the file $1, and fails when pg_dump
# does or when what it wrote could not be restored, as a dump of an empty database. pg_dump gives
# up when a table stays locked: what waits for pg_dump in turn would stop the board.
dump_pg() {
	compose exec -T postgres pg_dump -U cardout -d cardout -Fc --lock-wait-timeout=60s >"$1" && [ -s "$1" ] || return 1
	if ! check_dump "$1"; then
		echo "the dump is not a complete archive of a CardOut database" >&2
		return 1
	fi
}

# new_tmp creates, for this user alone, the file a dump is written to in the directory $1, and
# prints its path. No one else names files so, which lets sweep_tmp remove them.
new_tmp() {
	mktemp -- "$1/.cardout-tmp.XXXXXX"
}

# sweep_tmp removes the files of new_tmp that killed runs left in the directory $1 over a day ago.
sweep_tmp() {
	local old ours='^\.cardout-tmp\.[A-Za-z0-9]{6}$'
	for old in "$1"/.cardout-tmp.*; do
		if [[ ${old##*/} =~ $ours ]] && [ -f "$old" ] && [ ! -L "$old" ] &&
			[ -n "$(find "$old" -mmin +1440 2>/dev/null)" ]; then
			rm -f -- "$old" || true
		fi
	done
}

# snapshot_pg dumps the compose PostgreSQL to the snapshot directory on the host before the
# new build starts and migrates it, and keeps the newest CARDOUT_SNAPSHOT_KEEP dumps. With no
# color running PostgreSQL is started alone for it; only a database without a schema yet has
# nothing to dump. A database on another host is its operator's to dump.
snapshot_pg() {
	local serving=1 left="the running version was left in place"
	if ! running_service cardout-blue && ! running_service cardout-green; then
		serving=0
		left="CardOut was not started"
	fi
	if [ "$(db_host)" != "postgres" ]; then
		if [ "$serving" -eq 1 ]; then
			echo "make up: warning: no pre-upgrade dump is taken for an external database" >&2
		fi
		return 0
	fi
	local keep schema dir tmp file
	if ! keep=$(keep_count "$(snapshot_keep)"); then
		echo "make up: CARDOUT_SNAPSHOT_KEEP must be a whole number of 1 or more; $left" >&2
		exit 1
	fi
	if [ "$serving" -eq 0 ]; then
		start_pg up "$left"
	fi
	if ! schema=$(schema_version); then
		echo "make up: could not read the schema version; $left" >&2
		exit 1
	fi
	if [ "$serving" -eq 0 ] && [ "$schema" -eq 0 ]; then
		return 0
	fi
	if ! dir=$(host_dir CARDOUT_SNAPSHOT_DIR ./cardout-data/snapshots); then
		echo "make up: could not create the snapshot directory; $left" >&2
		exit 1
	fi
	if ! dir_private "$dir"; then
		echo "make up: $dir is writable by other users, so no dump was taken and $left; chmod 700 $dir" >&2
		exit 1
	fi
	tmp=$(new_tmp "$dir")
	cleanup_tmp=$tmp
	if ! dump_pg "$tmp"; then
		echo "make up: could not dump the database; $left" >&2
		exit 1
	fi
	file=$dir/cardout-$(date -u +%Y%m%dT%H%M%SZ)-schema$schema.dump
	mv "$tmp" "$file"
	cleanup_tmp=""
	echo "make up: dumped the database to $file" >&2
	local dumps=("$dir"/cardout-*-schema*.dump) i
	for ((i = 0; i < ${#dumps[@]} - keep; i++)); do
		rm -f "${dumps[$i]}"
	done
	sweep_tmp "$dir"
}

# snapshot_db saves the database before the new build starts and migrates it, while the
# running version keeps serving. SQLite is copied to /data/snapshots in the volume by the new
# image; PostgreSQL is dumped to the host.
snapshot_db() {
	if [ "$(db_driver)" = "postgres" ]; then
		snapshot_pg
		return 0
	fi
	if [ "$(db_driver)" != "sqlite" ]; then
		return 0
	fi
	if ! compose run --rm --no-deps --pull never -T cardout-blue snapshot --dir /data/snapshots --keep "$(snapshot_keep)"; then
		echo "make up: could not snapshot the database; the running version was left in place" >&2
		exit 1
	fi
}

# record_value prints the value of key $1 in the rollback record $2, or nothing.
record_value() {
	if [ -f "$2" ]; then
		sed -n "s/^$1=//p" "$2" | tail -n 1
	fi
}

# write_record notes the image now serving and its schema version for make rollback, and the
# image and schema it replaced. A rebuild under the same tag keeps the previous pair, so a
# rollback never points at the build it would leave. Only the current and the previous
# image keep their tag: the one before them loses it, unless its name in the record is not
# one make up builds. The new version already serves when this runs, so a record that
# cannot be written is a warning, and the stale one is removed.
write_record() {
	local image=$1 dir file schema current previous_image previous_schema stale="" tmp
	if ! dir=$(host_dir CARDOUT_STATE_DIR ./cardout-data/deploy 2>/dev/null); then
		echo "make up: warning: could not create the state directory, so no rollback record was written" >&2
		return 0
	fi
	file=$dir/rollback
	if ! dir_private "$dir"; then
		rm -f "$file" 2>/dev/null || true
		echo "make up: warning: $dir is writable by other users, so no rollback record was written; chmod 700 $dir" >&2
		return 0
	fi
	if ! schema=$(schema_version); then
		rm -f "$file" 2>/dev/null || true
		echo "make up: warning: could not read the schema version, so no rollback record was written" >&2
		return 0
	fi
	current=$(record_value current_image "$file")
	previous_image=$(record_value previous_image "$file")
	previous_schema=$(record_value previous_schema "$file")
	if [ -n "$current" ] && [ "$current" != "$image" ]; then
		stale=$previous_image
		previous_image=$current
		previous_schema=$(record_value current_schema "$file")
	fi
	if ! tmp=$(mktemp "$file.XXXXXX" 2>/dev/null); then
		rm -f "$file" 2>/dev/null || true
		echo "make up: warning: could not write to $dir, so no rollback record was written" >&2
		return 0
	fi
	cleanup_tmp=$tmp
	chmod 600 "$tmp"
	printf '%s\n' "current_image=$image" "current_schema=$schema" \
		"previous_image=$previous_image" "previous_schema=$previous_schema" \
		"written=$(date -u +%Y-%m-%dT%H:%M:%SZ)" >"$tmp"
	mv "$tmp" "$file"
	cleanup_tmp=""
	if [ "$stale" != "$image" ] && [ "$stale" != "$previous_image" ] && valid_image "$stale"; then
		docker rmi -- "$stale" >/dev/null 2>&1 || true
	fi
}

cmd_up() {
	take_lock "make up"
	check_pg_password up
	check_pg_role up
	check_pg_name
	check_admins
	ready_wait=$(ready_tries up) || exit 1
	check_cpus
	check_network "make up"
	warn_modes
	local version commit image
	version=$(build_version)
	commit=$(build_commit)
	image=cardout:$commit
	echo "make up: building cardout:local, also tagged $image" >&2
	docker build --build-arg "VERSION=$version" --build-arg "COMMIT=$commit" \
		-t cardout:local -t "$image" -f deploy/Dockerfile .
	snapshot_db
	local blue=0 green=0
	if running_service cardout-blue; then
		blue=1
	fi
	if running_service cardout-green; then
		green=1
	fi
	if [ "$blue" -eq 1 ] && [ "$green" -eq 1 ]; then
		if color_ready cardout-blue; then
			drop_color cardout-green
			green=0
		elif color_ready cardout-green; then
			drop_color cardout-blue
			blue=0
		else
			drop_color cardout-blue
			drop_color cardout-green
			blue=0
			green=0
		fi
	fi
	if [ "$blue" -eq 0 ] && [ "$green" -eq 0 ]; then
		fresh_blue
	elif [ "$blue" -eq 1 ]; then
		switch_to cardout-blue cardout-green
	else
		switch_to cardout-green cardout-blue
	fi
	write_record "$image"
	warn_bind
	echo "CardOut is ready at $(public_url)"
}

# record_file prints where the rollback record is, without creating its directory.
record_file() {
	local dir
	dir=$(env_file_value CARDOUT_STATE_DIR)
	printf '%s/rollback' "${dir:-./cardout-data/deploy}"
}

# rollback_plan says what make rollback would do and how to confirm it.
rollback_plan() {
	local current_image=$1 current_schema=$2 previous_image=$3 previous_schema=$4
	{
		echo "make rollback: this replaces the running version with the one before it:"
		echo "  running:   $current_image (schema $current_schema)"
		echo "  previous:  $previous_image (schema $previous_schema)"
		if [ "$current_schema" = "$previous_schema" ]; then
			echo "make rollback: the schema stays at version $previous_schema."
		else
			echo "make rollback: the schema is migrated down to version $previous_schema; data written since the switch is kept."
		fi
		echo "make rollback: CardOut is down while this runs."
		echo "make rollback: to go ahead, run make rollback CONFIRM=$previous_image"
	} >&2
}

# set_aside prints, for make $1, the commands that keep the current PostgreSQL database under
# another name and restore the dump $2, quoted for the shell, into a new one, and the one that
# undoes them. The owner is the role that restores: the DSN's, or for the superuser the one
# deploy/postgres gives the database. docker compose exec reads its input, so without
# </dev/null it would swallow the lines pasted after it.
set_aside() {
	local aside owner
	aside=cardout_aside_$(date -u +%Y%m%d_%H%M%S)
	owner=$(db_user)
	if [ "$owner" = "cardout" ]; then
		owner=cardout_app
	fi
	cat >&2 <<MSG
make $1: to set the current database aside as $aside and restore into a new one, run here, in $PWD:
  deploy/compose.sh dc --profile green stop cardout-blue cardout-green
  deploy/compose.sh dc --profile pg exec -T postgres psql -U cardout -d postgres -v ON_ERROR_STOP=1 -c 'ALTER DATABASE cardout RENAME TO $aside' </dev/null
  deploy/compose.sh dc --profile pg exec -T postgres createdb -U cardout -O $(printf '%q' "$owner") cardout </dev/null
  make restore FILE=$2
make $1: if one of them fails, this puts the current database back; it drops only an empty one:
  deploy/compose.sh put-back $aside
MSG
}

# rollback_restore tells how to get past a failed down migration: the newest snapshot make up
# took before an upgrade, and the command that restores it. CardOut stays stopped.
rollback_restore() {
	local want=$1 image=$2 dir newest
	echo "make rollback: migrate down-to $want failed; CardOut stays stopped and nothing serves" >&2
	if [ "$(db_driver)" = "postgres" ] && [ "$(db_host)" != "postgres" ]; then
		echo "make rollback: the database is external, so make up took no pre-upgrade dump of it" >&2
		echo "make rollback: restore it from your own backup with pg_restore" >&2
	elif [ "$(db_driver)" = "postgres" ]; then
		dir=$(env_file_value CARDOUT_SNAPSHOT_DIR)
		dir=${dir:-./cardout-data/snapshots}
		local dumps=("$dir"/cardout-*-schema*.dump)
		newest=${dumps[$((${#dumps[@]} - 1))]}
		if ! dir_private "$dir"; then
			echo "make rollback: $dir is writable by other users, so no dump in it is named; chmod 700 $dir" >&2
			set_aside rollback "<dump>"
		elif [ -f "$newest" ]; then
			echo "make rollback: the newest pre-upgrade dump is $newest" >&2
			set_aside rollback "$(printf '%q' "$newest")"
		else
			echo "make rollback: there is no pre-upgrade dump in $dir" >&2
			set_aside rollback "<dump>"
		fi
	else
		newest=$(compose run --rm --no-deps --pull never -T --entrypoint sh cardout-blue \
			-c 'ls /data/snapshots/cardout-*.db 2>/dev/null | tail -n 1' 2>/dev/null || true)
		if [ -n "$newest" ]; then
			echo "make rollback: the newest pre-upgrade snapshot is $newest, in the data volume" >&2
		else
			newest="/data/snapshots/<newest>.db"
			echo "make rollback: the pre-upgrade snapshots are in /data/snapshots, in the data volume" >&2
		fi
		echo "make rollback: restore it with: deploy/compose.sh dc run --rm --no-deps cardout-blue restore --file $newest" >&2
	fi
	echo "make rollback: then run make rollback CONFIRM=$image again" >&2
}

# cmd_rollback goes back to the version the last make up replaced: it stops CardOut, migrates
# the schema down with the image that moved it up, tags the previous image cardout:local and
# starts it as blue. Rows written since the switch stay.
cmd_rollback() {
	local confirm=$1 file current_image current_schema previous_image previous_schema
	if [ -n "$confirm" ]; then # without it this only prints the plan
		take_lock "make rollback"
	fi
	file=$(record_file)
	if [ ! -f "$file" ]; then
		echo "make rollback: there is no rollback record at $file; make up writes it" >&2
		exit 1
	fi
	if ! dir_private "${file%/*}"; then
		echo "make rollback: ${file%/*} is writable by other users, so its rollback record is not used; nothing was changed" >&2
		echo "make rollback: chmod 700 ${file%/*}, check that $file names the images you expect, and run make rollback again" >&2
		exit 1
	fi
	current_image=$(record_value current_image "$file")
	current_schema=$(record_value current_schema "$file")
	previous_image=$(record_value previous_image "$file")
	previous_schema=$(record_value previous_schema "$file")
	if [ -z "$previous_image" ]; then
		echo "make rollback: $file names no previous version, so there is nothing to roll back to" >&2
		exit 1
	fi
	if ! valid_image "$previous_image"; then
		echo "make rollback: $file names a previous version that is not an image make up builds; nothing was changed" >&2
		exit 1
	fi
	case "$previous_schema" in
	"" | *[!0-9]*)
		echo "make rollback: $file names no schema version for $previous_image; nothing was changed" >&2
		exit 1
		;;
	esac
	if [ "$confirm" != "$previous_image" ]; then
		if [ -n "$confirm" ]; then
			echo "make rollback: CONFIRM=$confirm is not the previous image; nothing was changed" >&2
		fi
		rollback_plan "$current_image" "$current_schema" "$previous_image" "$previous_schema"
		exit 1
	fi
	ready_wait=$(ready_tries rollback) || exit 1
	if ! docker image inspect -- "$previous_image" >/dev/null 2>&1; then
		echo "make rollback: the image $previous_image is gone; nothing was changed" >&2
		exit 1
	fi
	check_network "make rollback"
	stop_colors
	if [ -n "$stop_failed" ]; then
		echo "make rollback: could not stop CardOut; nothing was changed" >&2
		exit 1
	fi
	local have
	if ! have=$(schema_version); then
		echo "make rollback: could not read the schema version; nothing was changed" >&2
		exit 1
	fi
	# From here the version that served no longer fits, so on_exit must not start it again.
	cleanup_start=""
	cleanup_rollback=$previous_image
	if [ "$have" -gt "$previous_schema" ]; then
		echo "make rollback: migrating the schema down from version $have to $previous_schema" >&2
		if ! compose run --rm --no-deps --pull never -T cardout-blue migrate down-to "$previous_schema"; then
			cleanup_rollback=""
			rollback_restore "$previous_schema" "$previous_image"
			exit 1
		fi
	fi
	if ! docker tag -- "$previous_image" cardout:local; then
		cleanup_rollback=""
		echo "make rollback: could not tag $previous_image as cardout:local; CardOut stays stopped, run make rollback CONFIRM=$previous_image again" >&2
		exit 1
	fi
	drop_color cardout-green
	compose up -d --no-build ${orphans:+"$orphans"} proxy >/dev/null
	compose up -d --no-build --no-deps --force-recreate cardout-blue >/dev/null
	if ! wait_exec cardout-blue 8080 /readyz '"status":"ready"' "$ready_wait" || ! wait_url "$(ready_url)" 60; then
		cleanup_rollback=""
		echo "make rollback: $previous_image did not become ready; see docker logs $(container_id cardout-blue)" >&2
		exit 1
	fi
	hold_restart "$(container_id cardout-blue)"
	local tmp
	if tmp=$(mktemp "$file.XXXXXX" 2>/dev/null); then
		cleanup_tmp=$tmp
		chmod 600 "$tmp"
		printf '%s\n' "current_image=$previous_image" "current_schema=$previous_schema" \
			"previous_image=" "previous_schema=" \
			"written=$(date -u +%Y-%m-%dT%H:%M:%SZ)" >"$tmp"
		mv "$tmp" "$file"
		cleanup_tmp=""
	else
		rm -f "$file" 2>/dev/null || true
		echo "make rollback: warning: could not rewrite $file" >&2
	fi
	cleanup_rollback=""
	echo "CardOut is back on $previous_image at $(public_url)"
}

# cmd_down removes the whole project, or in shared mode CardOut's three containers alone: down
# would take the other services and the network with it.
cmd_down() {
	if [ -n "$shared" ]; then
		take_lock "make down"
		dc stop proxy cardout-blue cardout-green
		dc rm -f proxy cardout-blue cardout-green
		return
	fi
	dc --profile green --profile pg down --remove-orphans
}

cmd_export() {
	local file=$1
	if [ -z "$file" ]; then
		echo "make export: set FILE=board.json" >&2
		exit 1
	fi
	local active
	if ! active=$(active_color); then
		echo "make export: CardOut is not running; run make up first" >&2
		exit 1
	fi
	local tmp
	tmp=$(mktemp "${file}.XXXXXX")
	cleanup_tmp=$tmp
	chmod 600 "$tmp"
	compose exec -T "$active" cardout export --file - >"$tmp"
	mv "$tmp" "$file"
	cleanup_tmp=""
	chmod 600 "$file"
	echo "exported $file" >&2
}

cmd_import() {
	local file=$1 mode=${2:-refuse}
	if [ -z "$file" ] || [ ! -f "$file" ]; then
		echo "make import: set FILE to an existing board file" >&2
		exit 1
	fi
	case "$mode" in
	refuse | replace) ;;
	*)
		echo "make import: ON_CONFLICT must be refuse or replace" >&2
		exit 1
		;;
	esac
	check_network "make import"
	stop_colors
	compose run --rm --no-deps --pull never -T cardout-blue import --file - --on-conflict="$mode" <"$file"
}

# stop_colors stops both colors and leaves the one that served to on_exit to start again.
# stop_failed is set when compose could not stop them.
stop_failed=""
stop_colors() {
	local active_id=""
	if running_service cardout-blue && color_ready cardout-blue; then
		active_id=$(container_id cardout-blue)
	elif running_service cardout-green && color_ready cardout-green; then
		active_id=$(container_id cardout-green)
	elif running_service cardout-blue; then
		active_id=$(container_id cardout-blue)
	elif running_service cardout-green; then
		active_id=$(container_id cardout-green)
	fi
	cleanup_start=$active_id
	compose stop -t 20 cardout-blue cardout-green >/dev/null 2>&1 || stop_failed=1
}

# publish gives the finished file $1 the name $2 unless something has it: a hard link neither
# replaces a file nor follows a symlink. Some network shares have no hard links; there mv -n
# leaves $1 where it is when the name is taken.
publish() {
	if ln -n -- "$1" "$2" 2>/dev/null; then
		rm -f -- "$1"
		return 0
	fi
	if [ -e "$2" ] || [ -L "$2" ]; then
		return 1
	fi
	mv -n -- "$1" "$2" && [ ! -e "$1" ]
}

cmd_backup() {
	local file=$1 dir
	if [ -z "$file" ]; then
		echo "make backup: set FILE=cardout-backup.db" >&2
		exit 1
	fi
	require_own_db backup
	if [ -e "$file" ] || [ -L "$file" ]; then
		echo "make backup: $file already exists" >&2
		exit 1
	fi
	dir=$(dirname -- "$file")
	if ! dir_private "$dir"; then
		echo "make backup: $dir is writable by other users, so no backup was written there; chmod go-w it, or name a FILE in another directory" >&2
		exit 1
	fi
	take_lock "make backup" 180
	local tmp
	tmp=$(new_tmp "$dir")
	cleanup_tmp=$tmp
	local active
	if [ "$(db_driver)" = "postgres" ]; then
		if ! dump_pg "$tmp"; then
			echo "make backup: could not dump the database, so $file was not written; PostgreSQL must be running and hold a CardOut database" >&2
			exit 1
		fi
	elif active=$(active_color); then
		compose exec -T "$active" cardout backup --file - >"$tmp"
	else
		check_network "make backup"
		compose run --rm --no-deps --pull never -T cardout-blue backup --file - >"$tmp"
	fi
	if ! publish "$tmp" "$file"; then
		echo "make backup: $file was created meanwhile or cannot be written; it was left as it is" >&2
		exit 1
	fi
	cleanup_tmp=""
	sweep_tmp "$dir"
	echo "backed up $file" >&2
}

# check_dump passes when the file $1 is a whole pg_dump archive of a CardOut database. Listing
# it reads the table of contents alone, so it is also read to the end: a dump cut short fails.
check_dump() {
	local toc
	toc=$(compose exec -T postgres pg_restore --list <"$1") || return 1
	case "$toc" in
	*" TABLE DATA public goose_db_version "*) ;;
	*) return 1 ;;
	esac
	compose exec -T postgres pg_restore -f /dev/null <"$1"
}

# admin_sql runs the SQL on its input as the superuser, in the database postgres: cardout_app owns
# the database cardout, and could leave code or settings in it for a superuser to run.
admin_sql() {
	compose exec -T postgres psql -X -U cardout -d postgres -v ON_ERROR_STOP=1 -At "$@"
}

# count_objects prints how many relations, functions and schemas of its own the compose
# PostgreSQL database holds; 0 is a new volume's. PostgreSQL reserves the names pg_*. It runs as
# the role $1, and the search_path it connects with wins over one set in the database.
count_objects() {
	compose exec -T postgres psql -X -U "$1" -d "dbname=cardout options=-csearch_path=pg_catalog" -v ON_ERROR_STOP=1 -At <<'SQL'
WITH own AS (
	SELECT oid, nspname FROM pg_catalog.pg_namespace WHERE nspname !~ '^pg_' AND nspname <> 'information_schema'
)
SELECT (SELECT pg_catalog.count(*) FROM pg_catalog.pg_class WHERE relnamespace IN (SELECT oid FROM own))
	+ (SELECT pg_catalog.count(*) FROM pg_catalog.pg_proc WHERE pronamespace IN (SELECT oid FROM own))
	+ (SELECT pg_catalog.count(*) FROM own WHERE nspname <> 'public');
SQL
}

# check_role stops make restore when the compose PostgreSQL has no login role $1, as a volume set
# up before CARDOUT_APP_DB_PASSWORD was set. The init script creates it on such a volume too; up
# first gives the container the script and the password in .env.
check_role() {
	local found
	found=$(admin_sql -v role="$1" <<<"SELECT pg_catalog.count(*) FROM pg_catalog.pg_roles WHERE rolname = :'role' AND rolcanlogin") || found=""
	case "$found" in
	1) return 0 ;;
	0) ;;
	*)
		echo "make restore: could not read the roles of PostgreSQL; nothing was changed" >&2
		exit 1
		;;
	esac
	echo "make restore: PostgreSQL has no login role \"$1\", which CARDOUT_DB_DSN connects as; nothing was changed" >&2
	if [ "$1" = "cardout_app" ]; then
		cat >&2 <<MSG
make restore: create it, with the password in CARDOUT_APP_DB_PASSWORD, and run make restore again:
  deploy/compose.sh dc --profile pg up -d --wait postgres </dev/null
  deploy/compose.sh dc --profile pg exec -T postgres sh /docker-entrypoint-initdb.d/10-cardout-app.sh </dev/null
MSG
	else
		echo "make restore: create it in psql with CREATE ROLE, make it the owner of the database cardout, and run make restore again" >&2
	fi
	exit 1
}

# hint_put_back names the database set aside last, when there is one and cardout, read as the role
# $1, is empty or missing: what failed was then the restore that was to replace it.
hint_put_back() {
	local aside
	case "$(count_objects "$1" 2>/dev/null || true)" in
	"" | 0) ;;
	*) return 0 ;;
	esac
	aside=$(admin_sql 2>/dev/null <<<"SELECT datname FROM pg_catalog.pg_database WHERE datname ~ '^cardout_aside_[0-9]{8}_[0-9]{6}\$' ORDER BY 1 DESC LIMIT 1") || aside=""
	if [ -n "$aside" ]; then
		echo "make restore: to put the database set aside before back instead, run:" >&2
		echo "  deploy/compose.sh put-back $aside" >&2
	fi
}

# colors_stopped passes when no color is up: one would migrate the empty database under a restore,
# and holds connections to it. $1 is the command, for the message.
colors_stopped() {
	if ! running_service cardout-blue && ! running_service cardout-green; then
		return 0
	fi
	echo "$1: CardOut is running; nothing was changed" >&2
	echo "$1: stop it with: deploy/compose.sh dc --profile green stop cardout-blue cardout-green" >&2
	return 1
}

# restore_pg restores the dump $1, made by make backup or make up, into the compose PostgreSQL. It
# connects as the role CARDOUT_DB_DSN names, which then owns all of it: the SQL in a dump runs
# with that role's rights, so for cardout_app a dump someone changed gains no superuser. It takes
# only an empty database, such as a new volume has, and drops nothing: a database in use is the
# operator's to set aside. One transaction restores all of the dump or none of it.
restore_pg() {
	local file=$1 objects role
	role=$(db_user)
	if [ -z "$role" ]; then
		echo "make restore: CARDOUT_DB_DSN names no user to restore as; nothing was changed" >&2
		exit 1
	fi
	if ! running_service postgres; then
		ready_wait=$(ready_tries restore) || exit 1
		start_pg restore "nothing was restored"
	fi
	check_role "$role"
	if ! check_dump "$file"; then
		echo "make restore: $file is not a complete pg_dump -Fc archive of a CardOut database; nothing was changed" >&2
		hint_put_back "$role"
		exit 1
	fi
	objects=$(count_objects "$role") || objects=""
	case "$objects" in
	0) ;;
	"" | *[!0-9]*)
		echo "make restore: could not read the database; nothing was changed" >&2
		hint_put_back "$role"
		exit 1
		;;
	*)
		echo "make restore: the database is not empty, and a dump is restored only into an empty one; nothing was changed" >&2
		set_aside restore "$(printf '%q' "$file")"
		exit 1
		;;
	esac
	colors_stopped "make restore" || exit 1
	if [ "$role" = "cardout" ]; then
		echo "make restore: warning: CARDOUT_DB_DSN connects as the superuser cardout, so the SQL in $file runs as a superuser" >&2
	fi
	cleanup_restore=1
	if ! compose exec -T postgres pg_restore -U "$role" --no-owner -d cardout --single-transaction --exit-on-error <"$file"; then
		cleanup_restore=""
		echo "make restore: could not restore $file; it was rolled back and the database is still empty" >&2
		hint_put_back "$role"
		exit 1
	fi
	cleanup_restore=""
	echo "restored $file; run make up to start CardOut, or make rollback again if that sent you here" >&2
}

# cmd_put_back undoes the commands set_aside prints, however many of them ran: it drops the
# database cardout when it is there and empty, and gives the one set aside as $1 its name back.
cmd_put_back() {
	local aside=$1 objects here ours='^cardout_aside_[0-9]{8}_[0-9]{6}$'
	if ! [[ $aside =~ $ours ]]; then
		echo "put-back: name the database to put back, cardout_aside_<date>_<time>" >&2
		exit 1
	fi
	if [ "$(db_driver)" != "postgres" ] || [ "$(db_host)" != "postgres" ]; then
		echo "put-back: CARDOUT_DB_DSN does not name the compose PostgreSQL" >&2
		exit 1
	fi
	take_lock put-back
	if ! running_service postgres; then
		echo "put-back: PostgreSQL is not running; start it with: deploy/compose.sh dc --profile pg up -d --wait postgres" >&2
		exit 1
	fi
	colors_stopped put-back || exit 1
	here=$(admin_sql -v aside="$aside" <<<"SELECT datname FROM pg_catalog.pg_database WHERE datname IN ('cardout', :'aside') ORDER BY 1") || here=""
	case "$here" in
	cardout$'\n'"$aside")
		objects=$(count_objects "$(db_user)") || objects=""
		if [ "$objects" != 0 ]; then
			echo "put-back: the database cardout is not empty, or could not be read; nothing was changed" >&2
			exit 1
		fi
		compose exec -T postgres dropdb -U cardout cardout </dev/null
		;;
	"$aside") ;;
	*)
		echo "put-back: there is no database $aside; nothing was changed" >&2
		exit 1
		;;
	esac
	admin_sql -v aside="$aside" <<<"ALTER DATABASE :\"aside\" RENAME TO cardout" >/dev/null
	echo "$aside is the database cardout again; run make up to start CardOut" >&2
}

cmd_restore() {
	local file=$1 damaged=${2:-}
	if [ -z "$file" ] || [ ! -f "$file" ]; then
		echo "make restore: set FILE to an existing backup" >&2
		exit 1
	fi
	case "$damaged" in
	"" | 1) ;;
	*)
		echo "make restore: REPLACE_DAMAGED must be 1 or unset" >&2
		exit 1
		;;
	esac
	require_own_db restore
	if [ "$(db_driver)" = "postgres" ]; then
		if [ -n "$damaged" ]; then
			echo "make restore: REPLACE_DAMAGED is for SQLite only" >&2
			exit 1
		fi
		# A volume PostgreSQL sets up without CARDOUT_APP_DB_PASSWORD never gets cardout_app.
		check_pg_password restore
		check_pg_role restore
		take_lock "make restore"
		restore_pg "$file"
		return
	fi
	take_lock "make restore"
	check_network "make restore"
	stop_colors
	if [ -n "$damaged" ]; then
		if [ -n "$stop_failed" ]; then
			echo "make restore: could not stop CardOut; nothing was restored" >&2
			exit 1
		fi
		# cut short, this may leave no database, and a color started then would create an empty one
		local start=$cleanup_start
		cleanup_start=""
		echo "make restore: CardOut stays stopped until this prints \"restored\"; if it never does, run it again before make up" >&2
		compose run --rm --no-deps --pull never -T cardout-blue restore --file - --replace-damaged <"$file"
		cleanup_start=$start
		echo "restored $file; any replaced database files are kept unread in the volume as cardout.db.pre-restore-<time>.damaged" >&2
		if [ -z "$start" ]; then
			echo "make restore: CardOut was not running; run make up to start it" >&2
		fi
		return
	fi
	compose run --rm --no-deps --pull never -T cardout-blue restore --file - <"$file"
	echo "restored $file; the replaced database is kept in the volume as cardout.db.pre-restore-<time>" >&2
}

case "${1:-}" in
up) cmd_up ;;
down) cmd_down ;;
rollback) cmd_rollback "${2:-}" ;;
dc)
	shift
	case " $* " in
	*" run "* | *" up "* | *" create "*) check_network "compose.sh dc" ;;
	esac
	dc "$@"
	;;
export) cmd_export "${2:-}" ;;
import) cmd_import "${2:-}" "${3:-}" ;;
backup) cmd_backup "${2:-}" ;;
restore) cmd_restore "${2:-}" "${3:-}" ;;
put-back) cmd_put_back "${2:-}" ;;
*)
	echo "usage: deploy/compose.sh up|down|rollback [IMAGE]|export FILE|import FILE [refuse|replace]|backup FILE|restore FILE [1]|put-back DATABASE|dc ARGS..." >&2
	exit 1
	;;
esac

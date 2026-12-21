#!/bin/bash
# make up / make down / make rollback / make export / make import / make backup / make restore,
# put-back, which undoes the commands make restore prints to set a database aside, and, for a
# project others share, upgrade and recover, which deploy/upgrade.sh runs.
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
# untouched is what shared mode says of a failure before any change: it may not know what runs.
untouched=""
if [ -n "$shared" ]; then
	orphans=""
	untouched="no color was touched"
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

# refuse_settings ends any command in shared mode over the settings $1 names. on_exit then tells
# whether a switch that was not finished left nothing serving.
refuse_settings() {
	echo "make: $1; nothing was changed" >&2
	local journal
	journal=$(state_file switch)
	if [ -e "$journal" ] || [ -L "$journal" ]; then
		unfinished=1
	fi
	exit 1
}

# check_shared stops every command in shared mode on a setting compose and this script would
# read differently, or that shared mode does not support, before anything is changed.
check_shared() {
	local env keys
	case "$shared" in
	/*) ;;
	*)
		refuse_settings "CARDOUT_COMPOSE_FILE must be an absolute path"
		;;
	esac
	if [ ! -f "$shared" ]; then
		refuse_settings "CARDOUT_COMPOSE_FILE names $shared, which is not a file"
	fi
	# compose puts this .env over the one CardOut is included with, which is all this script reads.
	env=$(dirname "$shared")/.env
	if [ -f "$env" ]; then
		if [ "$env" -ef .env ]; then
			refuse_settings "$env is CardOut's own .env, so the parent file CARDOUT_COMPOSE_FILE names must be in another directory"
		fi
		# compose skips a byte order mark, so a key after one counts
		keys=$(LC_ALL=C sed -nE -e $'1s/^\xef\xbb\xbf//' -e 's/^[[:space:]]*(export[[:space:]]+)?(CARDOUT_[A-Za-z0-9_]*)[[:space:]]*[=:].*/\2/p' "$env" |
			sort -u | tr '\n' ' ')
		if [ -n "$keys" ]; then
			refuse_settings "$env sets ${keys% }, which would win over $PWD/.env; move it there"
		fi
	fi
	if [ "$(db_driver)" != "sqlite" ]; then
		refuse_settings "CARDOUT_COMPOSE_FILE supports SQLite only, so CARDOUT_DB_DRIVER must be sqlite or unset"
	fi
}

# ipv4_number prints the dotted quad $1 as a number, and fails on anything else.
ipv4_number() {
	local part='(0|[1-9][0-9]{0,2})' re n=0 i
	re="^$part\\.$part\\.$part\\.$part\$"
	[[ $1 =~ $re ]] || return 1
	for i in 1 2 3 4; do
		((BASH_REMATCH[i] <= 255)) || return 1
		n=$((n * 256 + BASH_REMATCH[i]))
	done
	printf '%s' "$n"
}

# ipv4_cidr sets cidr_net and cidr_mask from the IPv4 range $1, and fails on anything else, on
# host bits that are set, and on a range of fewer than four addresses.
ipv4_cidr() {
	local bits=${1#*/}
	[[ $1 == */* && $bits =~ ^(0|[1-9][0-9]?)$ ]] && ((bits <= 30)) || return 1
	cidr_net=$(ipv4_number "${1%/*}") || return 1
	cidr_mask=$(((0xffffffff << (32 - bits)) & 0xffffffff))
	((cidr_net == (cidr_net & cidr_mask)))
}

# network_fits passes when, in the subnet $1 with the gateway $2, $3 is an address a container can
# have other than the gateway, and $4 is a range of the subnet that holds neither: Docker gives
# dynamic addresses from $4 alone, so no color can take the proxy's.
network_fits() {
	local cidr_net cidr_mask net mask gateway address
	ipv4_cidr "$1" && gateway=$(ipv4_number "$2") && address=$(ipv4_number "$3") || return 1
	net=$cidr_net mask=$cidr_mask
	((
		(address & mask) == net && address != net && address != (net | (~mask & 0xffffffff)) &&
			address != gateway
	)) || return 2
	ipv4_cidr "$4" || return 3
	((
		cidr_mask >= mask && (cidr_net & mask) == net &&
			(address & cidr_mask) != cidr_net && (gateway & cidr_mask) != cidr_net
	)) || return 3
}

# check_network stops $1 in shared mode when the network settings do not fit together, or when
# CardOut's network exists with another subnet, gateway or range than the settings name. compose
# run and up would replace it: they detach the running containers, then fail on a service of the
# parent that was never attached, and nothing serves. The defaults are those of
# compose.shared.yaml.
check_network() {
	if [ -z "$shared" ]; then
		return 0
	fi
	local project have subnet gateway address range rc=0
	subnet=$(compose_value CARDOUT_SUBNET)
	subnet=${subnet:-172.31.250.0/28}
	gateway=$(compose_value CARDOUT_GATEWAY)
	gateway=${gateway:-172.31.250.1}
	address=$(compose_value CARDOUT_PROXY_ADDRESS)
	address=${address:-172.31.250.2}
	range=$(compose_value CARDOUT_IP_RANGE)
	range=${range:-172.31.250.8/29}
	network_fits "$subnet" "$gateway" "$address" "$range" || rc=$?
	case $rc in
	0) ;;
	3)
		echo "$1: CARDOUT_IP_RANGE $range must be a range of CARDOUT_SUBNET $subnet that holds neither CARDOUT_GATEWAY $gateway nor CARDOUT_PROXY_ADDRESS $address; nothing was changed" >&2
		exit 1
		;;
	*)
		echo "$1: CARDOUT_PROXY_ADDRESS $address must be an address of CARDOUT_SUBNET $subnet other than its first, its last and CARDOUT_GATEWAY $gateway; nothing was changed" >&2
		exit 1
		;;
	esac
	if ! project=$(dc config | sed -n 's/^name: //p') || [ -z "$project" ]; then
		echo "$1: could not read $shared; nothing was changed" >&2
		exit 1
	fi
	project=${project//\"/}
	if ! have=$(docker network inspect "${project}_cardout" \
		--format '{{range .IPAM.Config}}{{.Subnet}} {{.Gateway}} {{.IPRange}}{{end}}' 2>/dev/null); then
		if have=$(docker network ls --filter "name=^${project}_cardout\$" --format '{{.Name}}') && [ -z "$have" ]; then
			return 0
		fi
		echo "$1: could not read the network ${project}_cardout; nothing was changed" >&2
		exit 1
	fi
	# Docker prints this for a network with no range
	have=${have%invalid Prefix}
	if [ "$have" = "$subnet $gateway $range" ]; then
		return 0
	fi
	cat >&2 <<MSG
$1: the network ${project}_cardout has the subnet, gateway and range ${have% }, not those of CARDOUT_SUBNET, CARDOUT_GATEWAY and CARDOUT_IP_RANGE; nothing was changed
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
		0) break ;;
		1) ;;
		*)
			echo "$1: warning: could not lock $PWD, so a backup running at the same time is not noticed" >&2
			break
			;;
		esac
		if [ "$tries" -le 0 ]; then
			echo "$1: a backup is running, or another make up, rollback or restore; nothing was changed, run this again once it is done" >&2
			if [ -n "$shared" ]; then
				quit 75
			fi
			exit 1
		fi
		if [ "$tries" -eq "${2:-0}" ]; then
			echo "$1: waiting for a running make up, rollback, restore or backup to finish" >&2
		fi
		tries=$((tries - 1))
		sleep 5
	done
	# the run that held the lock may have switched versions
	if [ -n "$shared" ]; then
		load_image
	fi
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
# change things was going back to, so one cut short says how to finish. In shared mode,
# cleanup_journal says that the journal notes that work too, and goes once it is undone.
cleanup_tmp=""
cleanup_restore=""
cleanup_drop=""
cleanup_schema=""
cleanup_start=""
cleanup_old=""
cleanup_rollback=""
cleanup_journal=""

# unfinished is set while the journal notes a switch that is neither finished nor undone.
unfinished=""

# stuck is set when undoing or finishing that switch failed. on_exit marks the journal with it
# when nothing serves in the end.
stuck=""

# bad_release is set when the new image itself failed /healthz or /readyz.
bad_release=""

# The exit statuses deploy/upgrade.sh tells apart are given by quit alone. releasing is set while
# a command that switches versions runs in shared mode: any other failure of it, such as the
# status of a docker command, becomes 1.
verdict=""
releasing=""
quit() {
	verdict=$1
	exit "$1"
}

clear_cleanup() {
	cleanup_drop=""
	cleanup_schema=""
	cleanup_start=""
	cleanup_old=""
	cleanup_journal=""
}

# undo_switch does the work the cleanup variables name, from dropping the new color to waiting
# for the previous one. It fails with 2 when that does not start, and with 1 for the rest.
undo_switch() {
	local runs=1
	if [ -n "$cleanup_drop" ]; then
		if [ -n "$cleanup_old" ]; then
			echo "make up: rollback: removing the new version ($cleanup_drop)" >&2
		fi
		drop_color "$cleanup_drop"
	fi
	if [ -n "$cleanup_journal" ]; then
		if [ -n "$cleanup_drop" ]; then
			runs=0
			running_service "$cleanup_drop" || runs=$?
		fi
		# the new version may have had the color of the previous one
		if [ -n "$cleanup_old" ] && { [ "$runs" -eq 1 ] || [ "$cleanup_old" != "$cleanup_drop" ]; } &&
			color_ready "$cleanup_old"; then
			echo "make up: rollback: the previous version ($cleanup_old) is still serving" >&2
			keep_color "$cleanup_old" && [ "$runs" -eq 1 ]
			return
		fi
		# migrating under a running server, or starting the previous one beside it, would not work
		if [ "$runs" -ne 1 ]; then
			echo "make up: rollback: could not stop the new version ($cleanup_drop)" >&2
			rollback_manual "$cleanup_schema" "$cleanup_start"
			return 1
		fi
		if [ "$journal_op" = up ] && [ -z "$cleanup_old" ]; then
			# the saved version did not start, and nothing ran before it
			compose stop -t 20 "$journal_new_color" >/dev/null 2>&1
			return
		fi
	fi
	if [ -n "$cleanup_schema" ] && ! rollback_schema "$cleanup_schema"; then
		rollback_manual "$cleanup_schema" "$cleanup_start"
		return 1
	fi
	if [ -n "$cleanup_old" ]; then
		echo "make up: rollback: starting the previous version ($cleanup_old)" >&2
	fi
	if [ -n "$cleanup_journal" ] && [ -n "$cleanup_old" ]; then
		if ! start_previous; then
			echo "make up: rollback: could not start the previous version ($cleanup_old)" >&2
			previous_manual "$cleanup_old"
			return 1
		fi
	elif [ -n "$cleanup_start" ] && ! start_id "$cleanup_start"; then
		echo "make: could not start the previous version again; run docker start $cleanup_start" >&2
		return 2
	fi
	if [ -n "$cleanup_old" ]; then
		if wait_exec "$cleanup_old" 8080 /readyz '"status":"ready"' "$(wait_tries 120)"; then
			echo "make up: rollback: the previous version ($cleanup_old) is ready again" >&2
			[ -z "$cleanup_journal" ] || keep_color "$cleanup_old"
		else
			echo "make up: rollback: the previous version ($cleanup_old) did not become ready; see Rollback in docs/modes.md" >&2
			[ -z "$cleanup_journal" ] || previous_manual "$cleanup_old"
			return 1
		fi
	fi
}

on_exit() {
	local rc=$? undone=0
	trap - EXIT
	trap '' INT TERM
	# a pull that a signal cut short
	local job
	for job in $(jobs -p); do
		kill -KILL "$job" 2>/dev/null || true
		wait "$job" 2>/dev/null || true
	done
	if [ -n "$releasing" ] && [ "$rc" -ne 0 ] && [ "$rc" -lt 128 ] && [ "$rc" != "$verdict" ]; then
		rc=1
	fi
	if [ -n "$cleanup_rollback" ] && [ -z "$shared" ]; then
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
	if [ -n "$cleanup_journal" ]; then
		# past the point of no return a rollback is for recover to finish
		if [ -z "$cleanup_rollback" ] && undo_journal && [ -n "$bad_release" ]; then
			rc=5
		fi
	else
		undo_switch || undone=$?
		if [ "$undone" -eq 1 ] || { [ "$undone" -ne 0 ] && [ "$rc" -eq 0 ]; }; then
			rc=1
		fi
	fi
	if [ -n "$unfinished" ]; then
		if any_ready; then
			echo "make: a version of CardOut serves, but the switch was not finished; run deploy/compose.sh recover" >&2
			if [ "$rc" -eq 0 ]; then
				rc=1
			fi
		else
			echo "make: nothing serves as far as docker compose can tell, and the switch was not finished; run deploy/compose.sh recover" >&2
			if [ -n "$stuck" ] && ! write_journal 1; then
				echo "make: warning: could not mark $(state_file switch) as stuck" >&2
			fi
			rc=6
		fi
	fi
	exit "$rc"
}
trap on_exit EXIT
catch_signals() {
	trap 'exit 130' INT
	trap 'exit 143' TERM
}
catch_signals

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
	if [ -n "$shared" ]; then
		{
			echo "make up: rollback failed before the previous version could be started."
			if [ -n "$cleanup_journal" ]; then
				echo "Once the cause is fixed, finish it with: deploy/compose.sh recover"
				echo "Only once CardOut serves the version you want, and recover still fails, remove $(journal_path)"
			fi
			echo "Without the down migration, a snapshot brings schema $want back; then run make up:"
			echo "  deploy/compose.sh dc run --rm --no-deps cardout-blue restore --file /data/snapshots/<newest>.db"
			echo "See Rollback in docs/modes.md."
		} >&2
		return
	fi
	{
		echo "make up: rollback failed; the previous version is stopped and nothing serves. To finish by hand:"
		echo "  1. deploy/compose.sh dc run --rm --no-deps -T cardout-blue migrate down-to $want </dev/null"
		echo "     (on SQLite, if that fails: deploy/compose.sh dc run --rm --no-deps cardout-blue restore --file /data/snapshots/<newest>.db)"
		echo "  2. docker start $id"
		echo "See Rollback in docs/modes.md."
	} >&2
}

# journal_path prints the absolute path of the journal, for a message.
journal_path() {
	local file
	file=$(state_file switch)
	case "$file" in
	/*) printf '%s' "$file" ;;
	*) printf '%s/%s' "$PWD" "${file#./}" ;;
	esac
}

# previous_manual tells how to go on when the previous version, the color $1, does not come back.
previous_manual() {
	local id
	id=$(container_id "$1") || id=""
	{
		echo "make up: rollback failed; the previous version is not ready. To finish by hand:"
		echo "  1. see why $1 is not ready: docker logs ${id:-$cleanup_start}"
		echo "  2. fix that and run: deploy/compose.sh recover"
		echo "  3. only once CardOut serves the version you want, and recover still fails, remove $(journal_path)"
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

# valid_version passes when $1 is a release's version, X.Y.Z without leading zeros.
valid_version() {
	local part='(0|[1-9][0-9]{0,4})'
	[[ $1 =~ ^$part\.$part\.$part$ ]]
}

# newer passes when version $1 is higher than version $2.
newer() {
	local i IFS=.
	# shellcheck disable=SC2206 # valid versions, split at the dots
	local a=($1) b=($2)
	for i in 0 1 2; do
		if [ "${a[i]}" -ne "${b[i]}" ]; then
			[ "${a[i]}" -gt "${b[i]}" ]
			return
		fi
	done
	return 1
}

# same_range passes when upgrade may go from version $2 to $1 by itself: patches of one minor
# while the major is 0, and patches and minors of one major after that.
same_range() {
	case "$2" in
	0.*) [ "${1%.*}" = "${2%.*}" ] ;;
	*) [ "${1%%.*}" = "${2%%.*}" ] ;;
	esac
}

# released_image passes when $1 is an image of a release, the only ones shared mode runs.
release_repo=ghcr.io/cmj0121/cardout
released_image() {
	case "$1" in
	"$release_repo":*) valid_version "${1#"$release_repo":}" ;;
	*) return 1 ;;
	esac
}

# valid_image passes when $1 is a tag make up builds: cardout:<commit>, cardout:<commit>-dirty
# or cardout:dev, or the image of a release. Nothing else read from the rollback record reaches
# a docker command.
valid_image() {
	local tag
	if released_image "$1"; then
		return 0
	fi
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

# put_file replaces the file $1 with the lines after its mode $2 in one step: a kill or a power
# cut leaves either the old file or the new one.
put_file() {
	local file=$1 mode=$2 tmp
	shift 2
	tmp=$(mktemp "$file.XXXXXX" 2>/dev/null) || return 1
	cleanup_tmp=$tmp
	if ! { printf '%s\n' "$@" >"$tmp" && chmod "$mode" "$tmp" && sync "$tmp" && mv -f "$tmp" "$file"; }; then
		rm -f "$tmp"
		cleanup_tmp=""
		return 1
	fi
	cleanup_tmp=""
}

# In shared mode the image to run is in .env.image, which the parent file's include reads after
# .env: saved_image is the one it names, or empty while nothing is installed. Compose takes the
# environment over both files, so use_image gives it the image $1 for this run alone, with the
# tags WUD is to look for from there.
saved_image=""
use_image() {
	export CARDOUT_IMAGE=$1
	CARDOUT_WUD_TAGS=$(wud_tags "${1##*:}")
	export CARDOUT_WUD_TAGS
}

# wud_tags prints the pattern of the tags upgrade may go to from version $1; see same_range.
wud_tags() {
	local rest=${1#*.}
	case "$1" in
	"") ;;
	0.*) printf '^0\\.%s\\.\\d+$' "${rest%%.*}" ;;
	*) printf '^%s\\.\\d+\\.\\d+$' "${1%%.*}" ;;
	esac
}

load_image() {
	saved_image=$(record_value CARDOUT_IMAGE .env.image)
	if [ -n "$saved_image" ] && ! released_image "$saved_image"; then
		refuse_settings "$PWD/.env.image names an image that is not a release of CardOut"
	fi
	use_image "$saved_image"
}

# save_image makes $1 the image every later command runs. Compose would expand the $ of the
# pattern without the quotes.
save_image() {
	if ! put_file .env.image 644 "CARDOUT_IMAGE=$1" "CARDOUT_WUD_TAGS='$(wud_tags "${1##*:}")'"; then
		echo "make: could not write $PWD/.env.image" >&2
		return 1
	fi
	saved_image=$1
}

# The journal, the file switch in the state directory, notes what a switch in shared mode replaces
# for as long as a kill or a reboot could leave nothing serving; recover_switch reads it.
journal_op=""
journal_old_color=""
journal_old_id=""
journal_old_image=""
journal_new_color=""
journal_new_image=""
journal_schema=""

# write_journal writes the journal; with $1 it is marked stuck, which deploy/upgrade.sh leaves to
# the operator.
write_journal() {
	put_file "$(state_file switch)" 600 "op=$journal_op" "old_color=$journal_old_color" \
		"old_id=$journal_old_id" "old_image=$journal_old_image" "new_color=$journal_new_color" \
		"new_image=$journal_new_image" "schema=$journal_schema" ${1:+"stuck=1"}
}

drop_journal() {
	rm -f "$(state_file switch)"
}

valid_color() {
	[ "$1" = cardout-blue ] || [ "$1" = cardout-green ]
}

# read_journal reads the journal $1 and fails on a value write_journal does not write. With nothing
# running before, there is no old color.
read_journal() {
	local id='^[0-9a-f]{12,64}$' number='^[0-9]{1,9}$'
	[ -f "$1" ] && [ ! -L "$1" ] && dir_private "${1%/*}" || return 1
	journal_op=$(record_value op "$1")
	journal_old_color=$(record_value old_color "$1")
	journal_old_id=$(record_value old_id "$1")
	journal_old_image=$(record_value old_image "$1")
	journal_new_color=$(record_value new_color "$1")
	journal_new_image=$(record_value new_image "$1")
	journal_schema=$(record_value schema "$1")
	case "$journal_op" in
	up) [ "$journal_old_color" != "$journal_new_color" ] || return 1 ;;
	rollback) ;;
	*) return 1 ;;
	esac
	if [ -n "$journal_old_color$journal_old_id" ]; then
		valid_color "$journal_old_color" && [[ $journal_old_id =~ $id ]] || return 1
	fi
	valid_color "$journal_new_color" && released_image "$journal_old_image" &&
		released_image "$journal_new_image" && [[ $journal_schema =~ $number ]]
}

# refuse_journal stops $1 while a switch is unfinished: it may yet migrate the database back.
refuse_journal() {
	if [ -n "$shared" ] && [ -e "$(state_file switch)" ]; then
		echo "$1: a switch of versions was not finished; nothing was changed, run deploy/compose.sh recover first" >&2
		exit 1
	fi
}

# is_held passes when upgrade must not install version $1: it failed, or make rollback left it.
is_held() {
	grep -qxF -- "$1" "$(state_file held)" 2>/dev/null
}

# set_held takes version $1 out of the file held, or with $2 puts it in.
set_held() {
	local file line lines=()
	file=$(state_file held)
	if [ -f "$file" ]; then
		while read -r line; do
			if valid_version "$line" && [ "$line" != "$1" ]; then
				lines+=("$line")
			fi
		done <"$file"
	fi
	if [ -n "${2:-}" ]; then
		lines+=("$1")
	fi
	if ! { [ "${#lines[@]}" -eq 0 ] && rm -f "$file"; } && ! put_file "$file" 600 ${lines[@]+"${lines[@]}"}; then
		echo "make up: warning: could not write $file, so upgrade does not know whether to leave out $1" >&2
	fi
}

# restore_saved puts the saved image and the record back to the version the journal replaces: a kill
# may have come after they were written. What preceded that version is not known any more.
restore_saved() {
	local saved recorded
	# saved_image may come from what serves, and not be saved yet
	saved=$(record_value CARDOUT_IMAGE .env.image) || return 1
	if [ "$saved" != "$journal_old_image" ]; then
		save_image "$journal_old_image" || return 1
	fi
	recorded=$(record_value current_image "$(state_file rollback)") || return 1
	if [ "$recorded" = "$journal_new_image" ] && [ "$recorded" != "$journal_old_image" ]; then
		reset_record "$journal_old_image" "$journal_schema" || return 1
	fi
}

# undo_journal undoes the switch in the journal and forgets it, and holds a bad release. It fails
# when that is not done.
undo_journal() {
	if ! { undo_switch && restore_saved; }; then
		stuck=1
		clear_cleanup
		return 1
	fi
	# the image that is saved is no release to hold: it has served
	if [ "$journal_new_image" = "$journal_old_image" ]; then
		bad_release=""
	fi
	if [ -n "$bad_release" ]; then
		set_held "${journal_new_image##*:}" 1
		echo "make up: ${journal_new_image##*:} is held: upgrade leaves it out until make up RELEASE=${journal_new_image##*:} succeeds" >&2
	fi
	drop_journal || return 1
	unfinished=""
	clear_cleanup
	if [ -n "$bad_release" ]; then
		docker rmi -- "$journal_new_image" >/dev/null 2>&1 || true
	fi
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

# running_service passes when $1 runs. In shared mode it fails with 2 when compose cannot tell.
running_service() {
	local svc=$1
	local list
	list=$(compose ps --status running --services 2>/dev/null) || [ -z "$shared" ] || return 2
	printf '%s\n' "$list" | grep -qx -- "$svc"
}

# is_running is running_service for a decision to change something: not knowing ends the run.
is_running() {
	local rc=0
	running_service "$1" || rc=$?
	[ "$rc" -ne 2 ] || state_unknown
	return "$rc"
}

state_unknown() {
	echo "make: docker compose could not tell which containers run; no color was touched" >&2
	exit 1
}

# container_id prints the container of $1; in shared mode one that has exited too, so a new
# version that crashes at once counts as a failed healthcheck.
container_id() {
	local svc=$1
	compose ps ${shared:+-a} -q "$svc" | head -n 1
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

any_ready() {
	color_ready cardout-blue || color_ready cardout-green
}

# image_of prints the image the container of the color $1 was made from, or nothing without one.
image_of() {
	local id
	id=$(container_id "$1") || return 1
	if [ -n "$id" ]; then
		docker inspect --format '{{.Config.Image}}' "$id"
	fi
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

# keep_color has Docker start the color $1 again after a reboot.
keep_color() {
	local id
	id=$(container_id "$1") && [ -n "$id" ] && hold_restart "$id"
}

# start_previous starts the container of the previous version the journal names, or makes a new
# one from its image when that is gone or nothing ran before.
start_previous() {
	local found=""
	if [ -n "$cleanup_start" ]; then
		found=$(docker ps -aq --no-trunc --filter "id=$cleanup_start") || return 1
	fi
	if [ -n "$found" ]; then
		docker start "$cleanup_start" >/dev/null
		return
	fi
	use_image "$journal_old_image"
	compose up -d --no-build --no-deps --force-recreate "$cleanup_old" >/dev/null
}

fail_health() {
	echo "make up: new version failed its healthcheck; the running version was left in place" >&2
	bad_release=1
	if [ -z "$cleanup_journal" ]; then
		drop_color "$1"
	fi
	exit 1
}

# fail_ready leaves dropping the new color, rolling the schema back and starting the old
# color to on_exit.
fail_ready() {
	echo "make up: new version did not become ready; rolling back to the previous version" >&2
	exit 1
}

# begin_journal notes the switch in the journal, and what on_exit undoes of it: the operation $1,
# the running color $2, its container $3 and image $4, then the new color $5, its image $6 and
# the schema version $7 to come back to, or for a rollback to go to. With nothing running $2 and
# $3 are empty, and undoing another version's start starts $4 in its color.
begin_journal() {
	journal_op=$1 journal_old_color=$2 journal_old_id=$3 journal_old_image=$4
	journal_new_color=$5 journal_new_image=$6 journal_schema=$7
	cleanup_old=$2
	cleanup_start=$3
	if [ "$1" = up ] && { [ -n "$2" ] || [ "$4" != "$6" ]; }; then
		cleanup_old=${2:-$5}
		cleanup_drop=$5
		cleanup_schema=$7
	fi
	unfinished=1
	cleanup_journal=1
	if ! write_journal; then
		unfinished=""
		clear_cleanup
		echo "make: could not write $(state_file switch); no color was touched" >&2
		exit 1
	fi
}

# finish_switch makes the color now serving, with the container $1, the one to keep. In shared
# mode it fails without a container to keep, saves the image, writes the record and drops the
# journal, deaf to signals: on_exit would undo a switch that is already saved. $2 is the version a rollback left, which upgrade must not bring back.
finish_switch() {
	if [ -z "$shared" ]; then
		clear_cleanup
		hold_restart "$1"
		return
	fi
	local version=${CARDOUT_IMAGE##*:}
	if [ -z "$1" ]; then
		echo "make: could not look up the container that now serves" >&2
		exit 1
	fi
	trap '' INT TERM
	hold_restart "$1"
	save_image "$CARDOUT_IMAGE"
	if [ -n "${2:-}" ]; then
		set_held "$2" 1
	elif is_held "$version"; then
		set_held "$version"
	fi
	# before the journal goes, so that after a kill recover writes it again
	if [ -n "${2:-}" ]; then
		reset_record "$CARDOUT_IMAGE" "$journal_schema"
	else
		write_record "$CARDOUT_IMAGE"
	fi
	drop_journal
	unfinished=""
	clear_cleanup
	cleanup_rollback=""
	catch_signals
}

switch_to() {
	local old=$1 new=$2
	local old_id schema
	old_id=$(container_id "$old")
	if [ -n "$shared" ] && [ -z "$old_id" ]; then
		state_unknown
	fi
	if ! schema=$(schema_version); then
		echo "make up: could not read the schema version; ${untouched:-the running version was left in place}" >&2
		exit 1
	fi
	if [ -n "$shared" ]; then
		begin_journal up "$old" "$old_id" "$saved_image" "$new" "$CARDOUT_IMAGE" "$schema"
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
		bad_release=1
		fail_ready
	fi
	if ! wait_url "$(ready_url)" 60; then
		fail_ready
	fi
	finish_switch "$id"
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
		if [ -n "$cleanup_journal" ] && ! color_ready cardout-blue; then
			bad_release=1
		fi
		exit 1
	fi
	local id
	id=$(container_id cardout-blue) || true # finish_switch does not take an empty one in shared mode
	finish_switch "$id"
}

# active_color prints the color that serves and fails without one: with 2 when compose cannot tell.
active_color() {
	local color rc
	for color in cardout-blue cardout-green; do
		rc=0
		running_service "$color" || rc=$?
		if [ "$rc" -eq 2 ]; then
			return 2
		fi
		if [ "$rc" -eq 0 ] && color_ready "$color"; then
			printf '%s\n' "$color"
			return 0
		fi
	done
	return 1
}

# find_active sets active to the color that serves and fails without one; not knowing ends the run.
find_active() {
	local rc=0
	active=$(active_color) || rc=$?
	[ "$rc" -ne 2 ] || state_unknown
	return "$rc"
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
		echo "make up: $dir $(private_why "$dir"), so no dump was taken and $left; $(private_fix "$dir")" >&2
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
		echo "make up: could not snapshot the database; ${untouched:-the running version was left in place}" >&2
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
		echo "make up: warning: $dir $(private_why "$dir"), so no rollback record was written; $(private_fix "$dir")" >&2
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

# pick_image chooses the image this run is to start in shared mode: the release $1 or, without
# one, the saved image. With $2 it is upgrade that asks: it goes only where
# same_range lets it, never to a held version, and replaces a running color only.
pick_image() {
	local release=$1 auto=$2 active image saved
	# A first install killed before it saved its image: what serves says what that is.
	if [ -z "$saved_image" ] && find_active; then
		image=$(image_of "$active") || state_unknown
		if ! released_image "$image"; then
			echo "make up: $active runs an image that is not a release of CardOut; nothing was changed, run make down first" >&2
			exit 1
		fi
		saved_image=$image
	fi
	saved=${saved_image##*:}
	if [ -z "$release" ] && [ -z "$saved" ]; then
		echo "make up: no version is installed yet; name one with make up RELEASE=X.Y.Z; nothing was changed" >&2
		exit 1
	fi
	if [ -n "$auto" ] && [ -n "$saved" ]; then
		if ! newer "$release" "$saved"; then
			echo "upgrade: $release is not newer than $saved; nothing to do" >&2
			quit 3
		fi
		if ! same_range "$release" "$saved"; then
			echo "upgrade: $release is not a version to go to from $saved without an operator; run make up RELEASE=$release" >&2
			quit 3
		fi
		if is_held "$release"; then
			echo "upgrade: $release is held, as it failed or make rollback left it; run make up RELEASE=$release to try it again" >&2
			quit 3
		fi
	fi
	if [ -n "$auto" ] && { [ -z "$saved" ] || ! { is_running cardout-blue || is_running cardout-green; }; }; then
		echo "upgrade: CardOut is not running; nothing was changed, start it with make up" >&2
		exit 1
	fi
	if [ -n "$release" ] && [ -n "$saved" ] && newer "$saved" "$release"; then
		echo "make up: $release is older than $saved, which is installed; nothing was changed, go back with make rollback" >&2
		exit 1
	fi
	if [ -n "$release" ]; then
		use_image "$release_repo:$release"
	else
		use_image "$saved_image"
	fi
}

# pull_image pulls the image $1 or ends the run; a pull changes nothing that runs.
pulled=""
pull_image() {
	echo "make up: pulling $1" >&2
	# in the background, as bash acts on a signal only once a command in the foreground ends
	docker pull -q "$1" >/dev/null &
	if ! wait "$!"; then
		echo "make up: could not pull $1; nothing was changed" >&2
		exit 1
	fi
	pulled=$1
}

# pull_early pulls the release $1 before the lock is taken, so that a slow registry holds up no
# backup or other command; $2 is set for upgrade. A release pick_image would refuse is not pulled,
# nor one the network would stop, and while a switch is to be recovered first fetch_image pulls
# under the lock, as before.
pull_early() {
	local release=$1 auto=$2 saved=${saved_image##*:}
	if [ -z "$release" ] || [ -e "$(state_file switch)" ] || [ -L "$(state_file switch)" ]; then
		return 0
	fi
	if [ -n "$auto" ] && { [ -z "$saved" ] || ! newer "$release" "$saved" || ! same_range "$release" "$saved" ||
		is_held "$release"; }; then
		return 0
	fi
	if [ -n "$saved" ] && newer "$saved" "$release"; then
		return 0
	fi
	check_network "make up"
	pull_image "$release_repo:$release"
}

# fetch_image pulls the image this run is to start, before anything running is touched, unless
# pull_early did. The saved one, which $1 is empty for, is pulled only when it is not on this host.
fetch_image() {
	local dir
	if ! dir=$(host_dir CARDOUT_STATE_DIR ./cardout-data/deploy) || ! dir_private "$dir"; then
		echo "make up: the state directory ${dir:-$(state_file .)} cannot be created, belongs to another user or is writable by other users, so nothing was changed" >&2
		exit 1
	fi
	if [ "$CARDOUT_IMAGE" = "$pulled" ]; then
		return 0
	fi
	if [ -z "$1" ] && docker image inspect -- "$CARDOUT_IMAGE" >/dev/null 2>&1; then
		return 0
	fi
	pull_image "$CARDOUT_IMAGE"
}

# cmd_up builds and starts this checkout, or in shared mode the release $1; $2 is set for upgrade.
cmd_up() {
	local release=${1:-} auto=${2:-}
	if [ -z "$shared" ] && [[ $release =~ ^v?[0-9] ]]; then
		echo "make up: RELEASE is for CARDOUT_COMPOSE_FILE only, as make up builds this checkout; nothing was changed" >&2
		exit 1
	fi
	if [ -n "$shared" ] && [ -n "$release" ] && ! valid_version "$release"; then
		echo "make up: a release is named X.Y.Z, such as 0.1.0; nothing was changed" >&2
		exit 1
	fi
	if [ -n "$shared" ]; then
		pull_early "$release" "$auto"
	fi
	take_lock "make up"
	if [ -n "$shared" ]; then
		releasing=1
		recover_switch
		pick_image "$release" "$auto"
	fi
	check_pg_password up
	check_pg_role up
	check_pg_name
	check_admins
	ready_wait=$(ready_tries up) || exit 1
	check_cpus
	check_network "make up"
	warn_modes
	local version commit image
	if [ -n "$shared" ]; then
		fetch_image "$release"
		image=$CARDOUT_IMAGE
	else
		version=$(build_version)
		commit=$(build_commit)
		image=cardout:$commit
		echo "make up: building cardout:local, also tagged $image" >&2
		docker build --build-arg "VERSION=$version" --build-arg "COMMIT=$commit" \
			-t cardout:local -t "$image" -f deploy/Dockerfile .
	fi
	snapshot_db
	local blue=0 green=0
	if is_running cardout-blue; then
		blue=1
	fi
	if is_running cardout-green; then
		green=1
	fi
	if [ -n "$shared" ] && [ -z "$saved_image" ]; then
		# what a first install that never became ready left
		drop_color cardout-blue
		drop_color cardout-green
		blue=0
		green=0
	fi
	if [ "$blue" -eq 1 ] && [ "$green" -eq 1 ]; then
		if color_ready cardout-blue; then
			drop_color cardout-green
			green=0
		elif color_ready cardout-green; then
			drop_color cardout-blue
			blue=0
		elif [ -n "$auto" ]; then
			echo "upgrade: both colors run and neither is ready; nothing was changed, run make up" >&2
			exit 1
		else
			drop_color cardout-blue
			drop_color cardout-green
			blue=0
			green=0
		fi
	fi
	if [ "$blue" -eq 0 ] && [ "$green" -eq 0 ]; then
		if [ -n "$auto" ]; then
			echo "upgrade: CardOut does not run any more; nothing was changed, start it with make up" >&2
			exit 1
		fi
		if [ -n "$shared" ] && [ -n "$saved_image" ]; then
			local schema
			if ! schema=$(schema_version); then
				echo "make up: could not read the schema version; CardOut was not started" >&2
				exit 1
			fi
			begin_journal up "" "" "$saved_image" cardout-blue "$image" "$schema"
		fi
		fresh_blue
	elif [ "$blue" -eq 1 ]; then
		switch_to cardout-blue cardout-green
	else
		switch_to cardout-green cardout-blue
	fi
	if [ -z "$shared" ]; then
		write_record "$image"
	fi
	warn_bind
	echo "CardOut is ready at $(public_url)"
}

# recover_switch finishes or undoes the switch a kill or a reboot cut short, and does nothing
# without a journal. Only one color is ever ready, so a previous one that is ready says the new
# one never took over.
recover_switch() {
	local file
	file=$(state_file switch)
	if [ ! -e "$file" ] && [ ! -L "$file" ]; then
		return 0
	fi
	if ! read_journal "$file"; then
		echo "recover: $file is not a journal this script wrote, or others can write to its directory; nothing was changed" >&2
		echo "recover: check which version serves, remove it, and run make up" >&2
		quit 6
	fi
	# on_exit then tells whether a version serves, whatever stops this
	unfinished=1
	ready_wait=$(ready_tries recover) || exit 1
	check_network recover
	echo "recover: the switch from ${journal_old_image##*:} to ${journal_new_image##*:} was not finished" >&2
	# a kill may have come while it was replaced
	if ! compose up -d --no-build proxy >/dev/null; then
		echo "recover: could not start the proxy" >&2
		stuck=1
		exit 1
	fi
	local id image
	if [ "$journal_op" = rollback ]; then
		id=$(container_id cardout-blue) || state_unknown
		image=$(image_of cardout-blue) || state_unknown
		if [ "$id" != "$journal_old_id" ] && [ "$image" = "$journal_new_image" ] && is_running cardout-blue &&
			wait_exec cardout-blue 8080 /readyz '"status":"ready"' "$ready_wait"; then
			use_image "$journal_new_image"
			finish_rollback "$journal_new_image" "$journal_schema"
		else
			run_rollback "$journal_new_image" "$journal_schema" 1
		fi
		return
	fi
	use_image "$journal_new_image"
	image=$(image_of "$journal_new_color") || state_unknown
	if { [ -z "$journal_old_color" ] || ! color_ready "$journal_old_color"; } &&
		[ "$image" = "$journal_new_image" ] && is_running "$journal_new_color" &&
		wait_exec "$journal_new_color" 8080 /readyz '"status":"ready"' "$ready_wait"; then
		id=$(container_id "$journal_new_color") || true # finish_switch does not take an empty one
		finish_switch "$id"
	else
		# deaf to signals, as on_exit is when it does this
		trap '' INT TERM
		cleanup_drop=$journal_new_color
		if [ -z "$journal_old_color" ] && [ "$image" = "$journal_old_image" ] && [ "$image" != "$journal_new_image" ]; then
			# killed while undoing it: the color is the previous version's already
			cleanup_drop=""
		fi
		cleanup_schema=$journal_schema
		cleanup_start=$journal_old_id
		cleanup_old=${journal_old_color:-$journal_new_color}
		cleanup_journal=1
		undo_journal || exit 1
		catch_signals
		use_image "$saved_image"
	fi
	echo "recover: CardOut serves ${saved_image##*:}" >&2
}

# shared_only stops the command $1 outside shared mode.
shared_only() {
	if [ -z "$shared" ]; then
		echo "$1: only for CARDOUT_COMPOSE_FILE; nothing was changed" >&2
		exit 1
	fi
}

# cmd_upgrade is make up RELEASE=$1 as deploy/upgrade.sh runs it, for the versions pick_image allows.
cmd_upgrade() {
	shared_only upgrade
	if [ -z "$1" ]; then
		echo "upgrade: name the version, such as 0.1.0" >&2
		exit 1
	fi
	cmd_up "$1" 1
}

cmd_recover() {
	shared_only recover
	take_lock recover 180
	releasing=1
	recover_switch
}

# state_file prints where the file $1 of the state directory is, without creating the directory.
state_file() {
	local dir
	dir=$(env_file_value CARDOUT_STATE_DIR)
	printf '%s/%s' "${dir:-./cardout-data/deploy}" "$1"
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
			echo "make rollback: $dir $(private_why "$dir"), so no dump in it is named; $(private_fix "$dir")" >&2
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
# the schema down with the image that moved it up, and starts the previous image as blue, tagged
# cardout:local or in shared mode by its name. Rows written since the switch stay.
cmd_rollback() {
	local confirm=$1 file current_image current_schema previous_image previous_schema
	if [ -n "$confirm" ]; then # without it this only prints the plan
		take_lock "make rollback"
		if [ -n "$shared" ]; then
			releasing=1
			recover_switch
			# the switch cut short was this rollback
			if [ "$journal_op" = rollback ] && [ "$saved_image" = "$confirm" ]; then
				return
			fi
		fi
	else
		refuse_journal "make rollback"
	fi
	file=$(state_file rollback)
	if [ ! -f "$file" ]; then
		echo "make rollback: there is no rollback record at $file; make up writes it" >&2
		exit 1
	fi
	if ! dir_private "${file%/*}"; then
		echo "make rollback: ${file%/*} $(private_why "${file%/*}"), so its rollback record is not used; nothing was changed" >&2
		echo "make rollback: $(private_fix "${file%/*}"), check that $file names the images you expect, and run make rollback again" >&2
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
	if [ -n "$shared" ] && ! released_image "$previous_image"; then
		echo "make rollback: $file names a previous version that is not a release of CardOut; nothing was changed" >&2
		exit 1
	fi
	if [ -n "$shared" ] && [ "$current_image" != "$saved_image" ]; then
		echo "make rollback: $file is not about the installed version; nothing was changed, run make up to write it again" >&2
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
	if [ -n "$shared" ]; then
		local color id=""
		color=$(serving_color) || state_unknown
		if [ -n "$color" ]; then
			id=$(container_id "$color") && [ -n "$id" ] || state_unknown
		fi
		begin_journal rollback "$color" "$id" "$saved_image" \
			cardout-blue "$previous_image" "$previous_schema"
	fi
	run_rollback "$previous_image" "$previous_schema"
}

# fail_rollback ends a rollback that left nothing serving; in shared mode the journal stays, and
# recover runs it to the end.
fail_rollback() {
	cleanup_rollback=""
	stuck=1
	exit 1
}

# run_rollback replaces what runs with the image $1, on the schema version $2. Each step can be
# run again, and $3 is set when recover does so: then it must get to the end.
run_rollback() {
	local previous_image=$1 previous_schema=$2 again=${3:-}
	if [ -n "$shared" ]; then
		use_image "$journal_old_image"
	fi
	stop_colors
	if [ -n "$stop_failed" ]; then
		echo "make rollback: could not stop CardOut; nothing was changed" >&2
		[ -z "$again" ] || fail_rollback
		exit 1
	fi
	local have
	if ! have=$(schema_version); then
		echo "make rollback: could not read the schema version; nothing was changed" >&2
		[ -z "$again" ] || fail_rollback
		exit 1
	fi
	# From here the version that served no longer fits, so on_exit must not start it again.
	cleanup_rollback=$previous_image
	clear_cleanup
	if [ "$have" -gt "$previous_schema" ]; then
		echo "make rollback: migrating the schema down from version $have to $previous_schema" >&2
		if ! compose run --rm --no-deps --pull never -T cardout-blue migrate down-to "$previous_schema"; then
			rollback_restore "$previous_schema" "$previous_image"
			fail_rollback
		fi
	fi
	if [ -n "$shared" ]; then
		use_image "$previous_image"
	elif ! docker tag -- "$previous_image" cardout:local; then
		cleanup_rollback=""
		echo "make rollback: could not tag $previous_image as cardout:local; CardOut stays stopped, run make rollback CONFIRM=$previous_image again" >&2
		exit 1
	fi
	drop_color cardout-green
	compose up -d --no-build ${orphans:+"$orphans"} proxy >/dev/null
	compose up -d --no-build --no-deps --force-recreate cardout-blue >/dev/null
	if ! wait_exec cardout-blue 8080 /readyz '"status":"ready"' "$ready_wait" || ! wait_url "$(ready_url)" 60; then
		echo "make rollback: $previous_image did not become ready; see docker logs $(container_id cardout-blue)" >&2
		fail_rollback
	fi
	finish_rollback "$previous_image" "$previous_schema"
}

# reset_record writes the record of the image $1 on the schema version $2 with no version before it.
reset_record() {
	local file tmp
	file=$(state_file rollback)
	if tmp=$(mktemp "$file.XXXXXX" 2>/dev/null); then
		cleanup_tmp=$tmp
		chmod 600 "$tmp"
		printf '%s\n' "current_image=$1" "current_schema=$2" \
			"previous_image=" "previous_schema=" \
			"written=$(date -u +%Y-%m-%dT%H:%M:%SZ)" >"$tmp" || return 1
		mv "$tmp" "$file" || return 1
		cleanup_tmp=""
	else
		rm -f "$file" 2>/dev/null || true
		echo "make rollback: warning: could not rewrite $file" >&2
	fi
}

# finish_rollback keeps the version now serving, the image $1 on the schema version $2, and
# writes the record of it. In shared mode the version it left is held and its image removed.
finish_rollback() {
	local previous_image=$1 previous_schema=$2 id
	id=$(container_id cardout-blue) || true # finish_switch does not take an empty one in shared mode
	finish_switch "$id" "${journal_old_image##*:}"
	if [ -z "$shared" ]; then
		reset_record "$previous_image" "$previous_schema"
	fi
	cleanup_rollback=""
	if [ -n "$shared" ]; then
		docker rmi -- "$journal_old_image" >/dev/null 2>&1 || true
	fi
	echo "CardOut is back on $previous_image at $(public_url)"
}

# cmd_down removes the whole project, or in shared mode CardOut's three containers alone: down
# would take the other services and the network with it.
cmd_down() {
	if [ -n "$shared" ]; then
		take_lock "make down"
		if [ -e "$(state_file switch)" ]; then
			echo "make down: warning: a switch of versions was not finished; the next deploy/compose.sh recover, also the one at boot, make up or make rollback finishes it and starts CardOut again" >&2
		fi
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
	if ! find_active; then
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
	refuse_journal "make import"
	check_network "make import"
	stop_colors
	refuse_running "make import"
	compose run --rm --no-deps --pull never -T cardout-blue import --file - --on-conflict="$mode" <"$file"
}

# serving_color prints the color that serves, else one that runs, or nothing. It fails when compose
# cannot tell.
serving_color() {
	local color rc=0
	active_color || rc=$?
	if [ "$rc" -ne 1 ]; then
		return "$rc"
	fi
	for color in cardout-blue cardout-green; do
		rc=0
		running_service "$color" || rc=$?
		if [ "$rc" -eq 0 ]; then
			echo "$color"
		fi
		if [ "$rc" -ne 1 ]; then
			return "$rc"
		fi
	done
}

# stop_colors stops both colors and leaves the one that served to on_exit to start again.
# stop_failed is set when compose could not stop them.
stop_failed=""
stop_colors() {
	local active
	active=$(serving_color) || state_unknown
	cleanup_start=""
	if [ -n "$active" ]; then
		cleanup_start=$(container_id "$active")
		if [ -n "$shared" ] && [ -z "$cleanup_start" ]; then
			state_unknown
		fi
		if [ -n "$unfinished" ]; then
			cleanup_old=$active
		fi
	fi
	compose stop -t 20 cardout-blue cardout-green >/dev/null 2>&1 || stop_failed=1
}

# refuse_running stops $1 in shared mode when stop_colors failed: the database is in use.
refuse_running() {
	if [ -n "$shared" ] && [ -n "$stop_failed" ]; then
		echo "$1: could not stop CardOut; nothing was changed" >&2
		exit 1
	fi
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
		# the operator named it, as a home directory under sudo: it is never handed to another user
		if [ -e "$dir" ] && [ ! -O "$dir" ]; then
			echo "make backup: $dir belongs to another user, so no backup was written there; name a FILE in a directory owned by $(id -un), or run it without sudo" >&2
		else
			echo "make backup: $dir is writable by other users, so no backup was written there; chmod go-w it, or name a FILE in another directory" >&2
		fi
		exit 1
	fi
	take_lock "make backup" 180
	# recover would wait for it with no version serving, and the database may yet migrate back
	refuse_journal "make backup"
	local tmp
	tmp=$(new_tmp "$dir")
	cleanup_tmp=$tmp
	local active
	if [ "$(db_driver)" = "postgres" ]; then
		if ! dump_pg "$tmp"; then
			echo "make backup: could not dump the database, so $file was not written; PostgreSQL must be running and hold a CardOut database" >&2
			exit 1
		fi
	elif find_active; then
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
	refuse_journal "make restore"
	check_network "make restore"
	stop_colors
	refuse_running "make restore"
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

if [ -n "$shared" ]; then
	check_shared
	load_image
fi

case "${1:-}" in
up) cmd_up "${2:-}" ;;
upgrade) cmd_upgrade "${2:-}" ;;
recover) cmd_recover ;;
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
	echo "usage: deploy/compose.sh up [X.Y.Z]|upgrade X.Y.Z|recover|down|rollback [IMAGE]|export FILE|import FILE [refuse|replace]|backup FILE|restore FILE [1]|put-back DATABASE|dc ARGS..." >&2
	exit 1
	;;
esac

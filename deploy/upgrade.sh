#!/bin/bash
# Installs the release a notice names, run by deploy/systemd/cardout-upgrade.{path,timer}, for a
# deployment with CARDOUT_COMPOSE_FILE only. The notice, cardout-data/notice/version, comes from a
# container that may be compromised, so it is only ever compared with the form X.Y.Z. The version
# it names stays in the file upgrade of the state directory until compose.sh upgrade gives a final
# answer: a temporary fault is tried 5 times, one per run. `upgrade.sh retry` starts that count
# again, `upgrade.sh recover` finishes or undoes at boot a switch that was cut short, and
# `upgrade.sh alert` only posts that a job ended without a word, for the units.
# Exit status: 0 nothing is left to do, 75 a version is still to be tried, 79 failed and the
# alert was posted or is owed, 1 failed without one.
set -euo pipefail
umask 077
# [0-9] is ten digits only here
LC_ALL=C

cd "$(cd "$(dirname "$0")" && pwd)/.."
. deploy/lib.sh

max_tries=5
max_looks=5
max_owed=5
# alerted is the exit status of a failed job that sees to its alert itself, as in backup.sh.
alerted=79
notice=./cardout-data/notice/version
state=$(env_file_value CARDOUT_STATE_DIR)
state=${state:-./cardout-data/deploy}
pending=$state/upgrade
journal=$state/switch
# What is told or still to be told is kept as empty files, owed.<kind> and told.<kind>, with
# .<version> after the kinds that have one: in the state directory, once ledger names it, or in the
# one the unit gives, which outlives a run but no reboot, when that cannot be written.
ledger=""
notes=${RUNTIME_DIRECTORY:-}
# The worst first, as the first that cannot be posted ends a round.
kinds="last down recover gaveup bad undone died unshared exposed state claim damaged malformed"

# message prints the alert for the kind $1 and the version $2.
message() {
	case "$1" in
	last) echo "the upgrade to $2 failed and nothing serves as far as Docker can tell; see the log of the job; it is not tried again before upgrade.sh retry" ;;
	down) echo "the upgrade to $2 failed and nothing serves as far as Docker can tell; see the log of the job" ;;
	recover) echo "a switch of versions that was cut short could not be finished, so CardOut may be down; see the log of the job" ;;
	gaveup) echo "the upgrade to $2 failed $max_tries times and is not tried again before upgrade.sh retry; see the log of the job" ;;
	bad) echo "version $2 did not become ready; the version before it serves again, and $2 is not tried again" ;;
	undone) echo "the job did not finish; see the journal of cardout-recover.service" ;;
	died) echo "the job did not finish; see the journal of cardout-upgrade.service" ;;
	unshared) echo "CARDOUT_COMPOSE_FILE is not set, and only a deployment with it upgrades itself; set it, or disable the cardout-upgrade and cardout-recover units" ;;
	exposed) echo "the state directory cannot be created, belongs to another user or is writable by other users; chown it to the user the job runs as and chmod 700 it" ;;
	state) echo "could not write the state directory, so the version to install is not noted and nothing is installed" ;;
	claim) echo "a notice could not be moved to the state directory, which must be writable and on the filesystem of cardout-data/notice" ;;
	damaged) echo "the file upgrade in the state directory was damaged and is removed; install the newest version with make up RELEASE=X.Y.Z" ;;
	malformed) echo "a notice that names no version X.Y.Z was dropped; check the container that writes it" ;;
	esac
}

# alerting passes when an alert channel is set, the Slack webhook or a Telegram token or chat.
alerting() {
	[ -n "$(compose_value CARDOUT_ALERT_SLACK_WEBHOOK)$(compose_value CARDOUT_ALERT_TELEGRAM_TOKEN)$(compose_value CARDOUT_ALERT_TELEGRAM_CHAT)" ]
}

# kept passes when a file $1, a pattern, is in either directory; put makes it, and drop removes it
# and fails when it stays.
kept() {
	local store file
	for store in "$ledger" "$notes"; do
		for file in "$store"/$1; do
			[ -z "$store" ] || [ ! -e "$file" ] || return 0
		done
	done
	return 1
}
put() {
	local store
	for store in "$ledger" "$notes"; do
		if [ -n "$store" ] && { : >"$store/$1"; } 2>/dev/null; then
			return 0
		fi
	done
	return 1
}
drop() {
	local store file
	for store in "$ledger" "$notes"; do
		[ -n "$store" ] || continue
		for file in "${store:?}"/$1; do
			rm -f "${file:?}" 2>/dev/null || true
		done
	done
	! kept "$1"
}

# known passes when the alert $1 was posted, or is owed, also as part of one that says more.
known() {
	kept "told.$1" || kept "owed.$1" && return 0
	case "$1" in
	gaveup.*) kept "owed.last.${1#*.}" ;;
	recover) kept "owed.last.*" || kept "owed.down.*" ;;
	*) return 1 ;;
	esac
}

# solved has the trouble $1 alert again when it comes back. What is owed for it stays owed.
solved() {
	drop "told.$1" && drop "told.$1.*" || true
}

# post posts the alert $1, such as bad.0.1.1, and only then notes that it was. The kinds that happen
# once are not noted, unless they stay owed as nothing can be removed there.
failed="" untold=""
post() {
	local kind=${1%%.*} version=""
	[ "$kind" = "$1" ] || version=${1#*.}
	alert upgrade "CardOut upgrade failed" "$(message "$kind" "$version")" || return 1
	if ! drop "owed.$1"; then
		put "told.$1" || true
	fi
	case "$kind" in
	last)
		put "told.gaveup.$version" || true
		put "told.down.$version" || true
		;;
	bad | damaged | undone) ;;
	*) put "told.$1" || true ;;
	esac
	case "$kind" in
	last | down)
		# it said so of the switch too
		if unfinished; then
			drop owed.recover || true
			put told.recover || true
		fi
		;;
	esac
}

# owe notes the alert $1 until it is posted, up to $max_owed of a kind.
owe() {
	local store file count=0
	for store in "$ledger" "$notes"; do
		for file in "$store/owed.${1%%.*}".*; do
			[ -z "$store" ] || [ ! -e "$file" ] || count=$((count + 1))
		done
	done
	[ "$count" -lt "$max_owed" ] && put "owed.$1" || return 1
	sync "$ledger" 2>/dev/null || true
}

# tell logs the failure $1 of version $2 and alerts, once for as long as it lasts. The alert is owed
# before it is posted, so neither a kill nor a fault of the channels loses it. Without an alert
# channel the run only fails.
tell() {
	local name=$1${2:+.$2}
	echo "upgrade: $(message "$1" "${2:-}")" >&2
	if ! alerting; then
		echo "upgrade: warning: neither CARDOUT_ALERT_SLACK_WEBHOOK nor CARDOUT_ALERT_TELEGRAM_TOKEN with CARDOUT_ALERT_TELEGRAM_CHAT is set, so no alert was sent" >&2
		untold=1
	elif known "$name"; then
		failed=1
	else
		owe "$name" || true
		if post "$name" || kept "owed.$name"; then
			failed=1
		else
			untold=1
		fi
	fi
}

# pay posts what earlier runs owe, up to the first that fails.
pay() {
	local kind store file name
	alerting || return 0
	for kind in $kinds; do
		for store in "$ledger" "$notes"; do
			[ -n "$store" ] || continue
			for file in "$store/owed.$kind" "$store/owed.$kind".*; do
				[ -e "$file" ] || continue
				name=${file##*/owed.}
				case "$kind" in
				last | down | gaveup | bad) valid_version "${name#"$kind".}" ;;
				*) [ "$name" = "$kind" ] ;;
				esac || {
					rm -f "${file:?}" 2>/dev/null || true
					continue
				}
				# the alert unit may be posting it right now
				if [ "$kind" = died ] && [ -n "$(find "$file" -mmin -2 2>/dev/null || true)" ]; then
					failed=1
					continue
				fi
				if kept "told.$name"; then
					drop "owed.$name" || true
					continue
				fi
				failed=1
				post "$name" || return 0
			done
		done
	done
}

# A signal never ends this script at once: it is passed to compose.sh, which then undoes its work,
# and no step of a claim is cut short. INT goes on as TERM, as bash starts a background command
# deaf to INT.
stopping="" child="" signalled=""
# shellcheck disable=SC2329 # the trap runs it
on_signal() {
	stopping=1
	signalled=1
	if [ -n "$child" ]; then
		kill -TERM "$child" 2>/dev/null || true
	fi
}
trap on_signal INT TERM

# run_compose runs compose.sh and returns its status once it has really ended: a trapped signal
# ends wait early, with a status above 128.
run_compose() {
	local rc=0 got
	deploy/compose.sh "$@" </dev/null &
	child=$!
	# a signal may have come before child was set
	if [ -n "$stopping" ]; then
		kill -TERM "$child" 2>/dev/null || true
	fi
	while :; do
		signalled=""
		got=0
		wait "$child" 2>/dev/null || got=$?
		# bash may not know a child any more whose status it gave
		if [ "$got" -eq 127 ] && [ "$rc" -gt 128 ]; then
			break
		fi
		rc=$got
		if [ "$rc" -le 128 ] || [ -z "$signalled" ]; then
			break
		fi
	done
	child=""
	return "$rc"
}

noticed() {
	[ -e "$notice" ] || [ -L "$notice" ]
}

# finish ends the run. cardout-upgrade.service slows down the next one after a failure, or while a
# notice is left.
finish() {
	if [ -n "$untold" ]; then
		exit 1
	fi
	# one stopped part-way, as by its time limit, died again
	if [ -z "$stopping" ]; then
		solved died
	fi
	if [ -n "$failed" ]; then
		exit "$alerted"
	elif [ -n "$version" ] && [ "$tries" -lt "$max_tries" ]; then
		exit 75
	fi
	exit 0
}

# take_turn waits for another upgrade.sh, as of an operator, to end: both write the pending file.
# The lock is the kernel's, on the open state directory, and compose.sh keeps it if this is killed.
take_turn() {
	local rc said=""
	exec 8<"$state"
	while [ -z "$stopping" ]; do
		rc=0
		if command -v flock >/dev/null 2>&1; then
			flock -n 8
		else
			perl -MFcntl=:flock -MErrno=EWOULDBLOCK -e \
				'open(my $f, "<&=", 8) or exit 2; flock($f, LOCK_EX | LOCK_NB) or exit($! == EWOULDBLOCK ? 1 : 2)'
		fi 2>/dev/null || rc=$?
		case "$rc" in
		0) return ;;
		1) ;;
		*)
			echo "upgrade: warning: could not lock $state, so another run at the same time is not noticed" >&2
			return
			;;
		esac
		if [ -z "$said" ]; then
			echo "upgrade: waiting for another run to finish" >&2
			said=1
		fi
		sleep 5
	done
}

valid_version() {
	local part='(0|[1-9][0-9]{0,4})'
	[[ $1 =~ ^$part\.$part\.$part$ ]]
}

# older passes when version $1 is lower than version $2, compared as numbers.
older() {
	[ "$1" != "$2" ] && [ "$(printf '%s\n' "$1" "$2" | sort -t. -k1,1n -k2,2n -k3,3n | head -n 1)" = "$1" ]
}

# The version to install, and how often that was tried.
version="" tries=0

save_pending() {
	local tmp
	if tmp=$(mktemp "$pending.XXXXXX" 2>/dev/null); then
		if printf '%s\n' "version=$version" "tries=$tries" >"$tmp" &&
			sync "$tmp" && mv -f "$tmp" "$pending"; then
			solved state
			return 0
		fi
		rm -f "${tmp:?}"
	fi
	tell state
	return 1
}

clear_pending() {
	version="" tries=0
	solved gaveup
	solved down
	if ! rm -f "${pending:?}" 2>/dev/null; then
		tell state
		return 1
	fi
	solved state
}

read_pending() {
	if [ ! -e "$pending" ] && [ ! -L "$pending" ]; then
		return 0
	fi
	if [ -f "$pending" ] && [ ! -L "$pending" ]; then
		version=$(sed -n 's/^version=//p' "$pending" | tail -n 1)
		tries=$(sed -n 's/^tries=//p' "$pending" | tail -n 1)
	fi
	if ! valid_version "$version" || ! [[ $tries =~ ^[0-$max_tries]$ ]]; then
		clear_pending || return 1
		tell damaged
	fi
}

# saved_version prints the version installed, as .env.image names it, or nothing.
saved_version() {
	local saved
	saved=$(sed -n 's|^CARDOUT_IMAGE=ghcr\.io/cmj0121/cardout:||p' .env.image 2>/dev/null | tail -n 1)
	if valid_version "$saved"; then
		printf '%s' "$saved"
	fi
}

# news posts that the version $1 was upgraded to $2, once: it is no alert, so it is never owed, and
# one that cannot be posted is lost.
news() {
	if alerting; then
		alert upgrade "CardOut upgraded ${1:-?} -> $2" || true
	fi
}

# drop_reached forgets a version that is given up once an operator has installed it or a later one.
drop_reached() {
	local saved
	if [ "$tries" -lt "$max_tries" ]; then
		return 0
	fi
	saved=$(saved_version)
	if [ -n "$saved" ] && ! older "$saved" "$version"; then
		clear_pending || true
	fi
}

# read_claims makes the version a claimed notice names the pending one, unless it is older than one
# that has tries left; a version that is given up may have been withdrawn, so it blocks none. A
# claim goes only once that is written, so one that a kill left behind is read by the next run.
read_claims() {
	local dir text
	for dir in "$state"/notice.??????; do
		if [ ! -d "$dir" ] || [ -L "$dir" ]; then
			continue
		fi
		if [ -e "$dir/version" ] || [ -L "$dir/version" ]; then
			text=""
			if [ -f "$dir/version" ] && [ ! -L "$dir/version" ]; then
				# bash would drop a NUL and every newline at the end
				text=$(head -c 64 "$dir/version" 2>/dev/null | tr '\0' '!' && echo .) || text=""
				text=${text%.}
				text=${text%$'\n'}
			fi
			if ! valid_version "$text"; then
				tell malformed
			elif solved malformed && [ -n "$version" ] && [ "$tries" -lt "$max_tries" ] && older "$text" "$version"; then
				echo "upgrade: a notice was ignored, as $text is older than $version, which is still to be tried" >&2
			elif [ "$text" != "$version" ]; then
				version=$text tries=0
				solved gaveup
				solved down
				save_pending || return 1
			fi
		fi
		unclaim "$dir"
	done
}

# unclaim removes the claim $1. What was claimed and is not a file, as a directory the container
# may still fill, is not removed with recursion, which it could keep busy: a directory loses what
# is in it at each call, and what that leaves stays, so read_claims meets it and calls this again
# at every run until the operator removes it.
unclaim() {
	local entry=$1/version
	if [ -d "$entry" ] && [ ! -L "$entry" ]; then
		rm -f "$entry"/* "$entry"/.[!.]* "$entry"/..?* 2>/dev/null || true
		rmdir "$entry" 2>/dev/null || true
	else
		rm -f "$entry" 2>/dev/null || true
	fi
	if ! rmdir "$1" 2>/dev/null; then
		echo "upgrade: could not remove $1; remove it once nothing writes to it" >&2
	fi
}

# device_id prints the number of the device the path $1 is on, as GNU or BSD stat gives it.
device_id() {
	stat -c %d -- "$1" 2>/dev/null || stat -f %d -- "$1" 2>/dev/null
}

# move_whole moves $1 to $2 with rename(2) alone, which fails where mv would copy: across a bind
# mount or into another btrfs subvolume, on the same device.
move_whole() {
	case "$(mv --help 2>/dev/null || true)" in
	*--no-copy*) mv -T --no-copy -- "$1" "$2" ;;
	*) perl -e 'rename($ARGV[0], $ARGV[1]) or exit 1' -- "$1" "$2" ;;
	esac
}

# claim takes the notice out of the container's reach before it is looked at. Only a rename does
# that: between filesystems mv would copy, whatever the size.
claim() {
	local dir from to
	if ! noticed; then
		solved claim
		return 0
	fi
	from=$(device_id "${notice%/*}") to=$(device_id "$state")
	if [ -n "$from" ] && [ "$from" = "$to" ] && dir=$(mktemp -d "$state/notice.XXXXXX" 2>/dev/null); then
		if move_whole "$notice" "$dir/version" 2>/dev/null; then
			read_claims
			return
		fi
		rmdir "$dir" 2>/dev/null || true
	fi
	if noticed; then
		tell claim
	fi
}

unfinished() {
	[ -e "$journal" ] || [ -L "$journal" ]
}
stuck() {
	unfinished && grep -qx 'stuck=1' "$journal" 2>/dev/null
}

# docker_answers waits up to 5 minutes for Docker, as after a boot: without it compose.sh would mark
# the switch as one only an operator can finish.
docker_answers() {
	local try
	for ((try = 0; try < 60; try++)); do
		if [ -n "$(docker info --format '{{.ServerVersion}}' 2>/dev/null || true)" ]; then
			return 0
		fi
		if [ -n "$stopping" ]; then
			return 1
		fi
		sleep 5
	done
	echo "upgrade: Docker does not answer" >&2
	return 1
}

# give_up tells that the pending version has no tries left, also when a kill ended the last one.
give_up() {
	if [ -n "$version" ] && [ "$tries" -ge "$max_tries" ] && ! known "gaveup.$version"; then
		tell gaveup "$version"
	fi
}

# try_pending tries the pending version and acts on the status alone, as compose.sh gives it. The try
# is counted before, so that a kill or a hang cannot repeat it for ever.
tried=""
try_pending() {
	local rc=0 this=$version before=$tries from
	tries=$((tries + 1))
	save_pending || return 0
	tried="$tried $this "
	from=$(saved_version)
	run_compose upgrade "$this" || rc=$?
	case "$rc" in
	0)
		echo "upgrade: $this is installed" >&2
		clear_pending || true
		news "$from" "$this"
		;;
	3) clear_pending || true ;;
	5)
		tell bad "$this"
		clear_pending || true
		;;
	75)
		echo "upgrade: $this waits for the command that holds the lock" >&2
		tries=$before
		save_pending || true
		;;
	*)
		if [ "$rc" -eq 6 ] && ! known "down.$this"; then
			if [ "$tries" -lt "$max_tries" ]; then
				tell down "$this"
			else
				tell last "$this"
			fi
		elif [ "$tries" -lt "$max_tries" ]; then
			echo "upgrade: $this was not installed (try $tries of $max_tries); the timer tries it again" >&2
		else
			give_up
		fi
		;;
	esac
}

case "${1:-}" in
"" | retry | recover) ;;
alert) ;;
*)
	echo "usage: deploy/upgrade.sh [retry|recover|alert]" >&2
	exit 2
	;;
esac

if [ -d "$state" ] && dir_private "$state"; then
	ledger=$state
fi

if [ "${1:-}" = alert ]; then
	# as backup.sh alert. cardout-recover.service runs it at its own end, however that went, and
	# systemd then gives the result and the status under other names.
	kind=died
	if [ -n "${SERVICE_RESULT:-}" ]; then
		kind=undone
	fi
	if [ "${SERVICE_RESULT:-}" = success ] || [ "${MONITOR_EXIT_STATUS:-${EXIT_STATUS:-}}" = "$alerted" ]; then
		exit 0
	fi
	tell "$kind"
	[ -z "$untold" ] && ! kept "owed.$kind"
	exit
fi

if [ "${1:-}" = recover ]; then
	if [ -z "$(env_file_value CARDOUT_COMPOSE_FILE)" ]; then
		tell unshared
	elif unfinished; then
		# every boot that fails to alerts
		solved recover
		if ! { docker_answers && run_compose recover; }; then
			tell recover
		fi
	fi
	finish
fi

if [ -z "$(env_file_value CARDOUT_COMPOSE_FILE)" ]; then
	pay
	tell unshared
	finish
fi
solved unshared
if ! mkdir -p "$state" 2>/dev/null || ! dir_private "$state"; then
	pay
	tell exposed
	finish
fi
ledger=$state
solved exposed
take_turn
if [ -n "$stopping" ]; then
	finish
fi
pay
# a day without a word about malformed notices is enough
for store in "$ledger" "$notes"; do
	if [ -n "$store" ] && [ -n "$(find "$store/told.malformed" -mtime +0 2>/dev/null || true)" ]; then
		solved malformed
	fi
done
read_pending || finish
drop_reached
if [ "${1:-}" = retry ]; then
	if [ -z "$version" ]; then
		echo "upgrade: no version is waiting to be tried again" >&2
	else
		tries=0
		solved gaveup
		solved down
		# owed from before, they would stand for the next failure once posted
		drop "owed.gaveup.$version" && drop "owed.last.$version" && drop "owed.down.$version" || true
		save_pending || finish
	fi
fi
give_up

# unrecovered is set when the switch that was cut short still is, and blocked when Docker is why.
unrecovered="" blocked=""
if ! unfinished; then
	solved recover
elif ! stuck; then
	if docker_answers; then
		rc=0
		run_compose recover || rc=$?
		case "$rc" in
		0) solved recover ;;
		75) ;;
		*) unrecovered=1 ;;
		esac
	else
		unrecovered=1
		blocked=1
	fi
fi

# A version is tried once a run. The path unit starts another run for a notice left after the last look.
read_claims || finish
for ((look = 0; look < max_looks; look++)); do
	if [ -n "$stopping" ]; then
		break
	fi
	claim || finish
	if [ -n "$blocked" ] || [ -z "$version" ] || [ "$tries" -ge "$max_tries" ]; then
		break
	fi
	case "$tried" in
	*" $version "*) break ;;
	esac
	try_pending
done
if [ -n "$version" ] && [ "$tries" -ge "$max_tries" ]; then
	echo "upgrade: $version failed $max_tries times; run deploy/upgrade.sh retry once the cause is gone" >&2
fi
# A stuck switch is recovered by no later run, so it is told whatever else happened. For another one
# an upgrade recovers first, so a version that was tried has met and counted the same failure.
if stuck; then
	known recover || tell recover
elif [ -n "$unrecovered" ] && [ -z "$stopping" ] && [ -z "$tried" ]; then
	tell recover
fi
finish

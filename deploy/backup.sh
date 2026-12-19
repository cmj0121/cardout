#!/bin/bash
# The scheduled backup of the compose deployment, run by deploy/systemd/cardout-backup.timer:
# writes cardout-<UTC>.db (SQLite) or .dump (PostgreSQL) to CARDOUT_BACKUP_DIR through
# compose.sh backup and keeps the newest CARDOUT_BACKUP_KEEP (14) of them. The directory must
# hold the file .cardout-backup. Any failure exits non-zero and, with CARDOUT_ALERT_SLACK_WEBHOOK
# set, posts one line there.
set -euo pipefail
umask 077

cd "$(cd "$(dirname "$0")" && pwd)/.."
. deploy/lib.sh

# alert posts the line $1 to the Slack webhook, in up to 3 attempts. The URL is a credential: curl
# reads it from its input, so it is in no argument list, and nothing here prints it.
alert() {
	local url try
	url=$(compose_value CARDOUT_ALERT_SLACK_WEBHOOK)
	case "$url" in
	"") return 0 ;;
	*[[:space:]\"\\]*) url="" ;;
	https://*) ;;
	*) url="" ;;
	esac
	if [ -z "$url" ]; then
		echo "backup: CARDOUT_ALERT_SLACK_WEBHOOK is not an https:// URL, so no alert was sent" >&2
		return 0
	fi
	for try in 1 2 3; do
		if printf 'url = "%s"\n' "$url" | curl -fs -g --max-time 10 -o /dev/null --config - \
			-H "Content-Type: application/json" --data "{\"text\":\"$1\"}"; then
			return 0
		fi
		if [ "$try" -lt 3 ]; then
			sleep 5
		fi
	done
	echo "backup: could not post the alert to Slack" >&2
}

# reason is what on_exit reports when the job fails; it goes into JSON as it is, so it is
# always fixed text.
reason="the job stopped part-way"
on_exit() {
	local rc=$?
	trap - EXIT
	trap '' INT TERM
	if [ "$rc" -ne 0 ]; then
		echo "backup: $reason" >&2
		alert "CardOut backup failed on $(uname -n | tr -cd 'A-Za-z0-9._-'): $reason"
	fi
	exit "$rc"
}
trap on_exit EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

fail() {
	reason=$1
	exit 1
}

# device prints the filesystem the path $1 is on, or nothing when it cannot be read.
device() {
	df -P -- "$1" 2>/dev/null | awk 'NR == 2 { print $1 }' || true
}

# warn_same_disk says when the backups share a filesystem with Docker's data: losing that disk
# would lose both. Docker Desktop keeps its data in a VM, where the path means nothing here.
warn_same_disk() {
	local root
	root=$(docker info --format '{{.DockerRootDir}}' 2>/dev/null || true)
	if [ -z "$root" ] || [ -z "$(device "$root")" ]; then
		echo "backup: warning: could not tell whether CARDOUT_BACKUP_DIR is on the same filesystem as Docker's data" >&2
	elif [ "$(device "$root")" = "$(device "$1")" ]; then
		echo "backup: warning: $1 is on the same filesystem as Docker's data ($root), so losing that disk loses both; use another disk or host" >&2
	fi
}

dir=$(env_file_value CARDOUT_BACKUP_DIR)
if [ -z "$dir" ]; then
	fail "CARDOUT_BACKUP_DIR is not set"
fi
# Not created when missing: that would hide a disk or share that is not mounted.
if [ ! -d "$dir" ]; then
	fail "CARDOUT_BACKUP_DIR is not a directory; create it, or mount it"
fi
# An unmounted share is often an empty directory, and the backup would land on this host's disk.
if [ ! -f "$dir/.cardout-backup" ]; then
	fail "CARDOUT_BACKUP_DIR holds no file .cardout-backup; mount the share, or if this is the right directory create the file once with touch"
fi
if ! dir_private "$dir"; then
	fail "CARDOUT_BACKUP_DIR is writable by other users; chmod 700 it"
fi
keep=$(env_file_value CARDOUT_BACKUP_KEEP)
if ! keep=$(keep_count "${keep:-14}"); then
	fail "CARDOUT_BACKUP_KEEP must be a whole number of 1 or more"
fi
warn_same_disk "$dir"

ext=db
if [ "$(db_driver)" = "postgres" ]; then
	ext=dump
fi
file=$dir/cardout-$(date -u +%Y%m%dT%H%M%SZ).$ext
if ! deploy/compose.sh backup "$file"; then
	fail "no backup was written; see the log of the job"
fi

# Only files named as above are pruned, and never the one just written, whatever the clock said
# when the others were.
ours='^cardout-[0-9]{8}T[0-9]{6}Z\.(db|dump)$'
others=()
for old in "$dir"/cardout-*; do
	if [[ ${old##*/} =~ $ours ]] && [ "$old" != "$file" ] && [ -f "$old" ] && [ ! -L "$old" ]; then
		others+=("$old")
	fi
done
for ((i = 0; i < ${#others[@]} - (keep - 1); i++)); do
	if ! rm -f -- "${others[$i]}"; then
		fail "the backup was written, but an old one could not be removed"
	fi
done

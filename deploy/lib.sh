# shellcheck shell=bash
# What compose.sh, backup.sh and upgrade.sh share: reading the settings, checking what they name
# and the alert of a job. All source it from the repository root, where .env is.

# env_file_value prints the setting $1 from the environment or, when it is unset or empty
# there, from .env, read as compose reads it: blanks around an unquoted value are dropped
# with a comment that follows a blank, and a quoted value ends at its closing quote.
env_file_value() {
	local key=$1
	local val=${!key-}
	if [ -n "$val" ]; then
		printf '%s' "$val"
		return
	fi
	if [ ! -f .env ]; then
		return
	fi
	local line
	line=$(grep -E "^${key}=" .env | tail -n 1 || true)
	line=${line#"${key}="}
	line=${line#"${line%%[![:blank:]]*}"}
	case "$line" in
	\"*\"*)
		line=${line#\"}
		line=${line%%\"*}
		;;
	\'*\'*)
		line=${line#\'}
		line=${line%%\'*}
		;;
	*)
		line=${line%% #*}
		line=${line%"${line##*[![:space:]]}"}
		;;
	esac
	printf '%s' "$line"
}

# compose_value prints the setting $1 as compose resolves it: an environment variable set to
# nothing is final, and .env is not read then.
compose_value() {
	local key=$1
	if [ "${!key+x}" ]; then
		printf '%s' "${!key}"
		return
	fi
	env_file_value "$key"
}

db_driver() {
	local driver
	driver=$(compose_value CARDOUT_DB_DRIVER)
	if [ -z "$driver" ]; then
		driver=sqlite
	fi
	printf '%s' "$driver"
}

# dir_private passes when the directory $1 belongs to the user this runs as and is not writable by
# its group or others, who could otherwise plant or replace the files make up and make rollback
# trust in it. An owner who is another user could give it write access at any time. A path that is
# not there passes, as before.
dir_private() {
	if [ -e "$1" ] && [ ! -O "$1" ]; then
		return 1
	fi
	case "$(ls -ldL "$1" 2>/dev/null)" in
	?????w* | ????????w*) return 1 ;;
	esac
	return 0
}

# private_why prints why dir_private refuses the directory $1, and private_fix the commands that
# make it private: an owner who is another user needs chown as well as chmod. private_fix is for
# CardOut's own directories only, never one the operator named, such as make backup's FILE.
private_why() {
	if [ -e "$1" ] && [ ! -O "$1" ]; then
		printf 'belongs to another user'
	else
		printf 'is writable by other users'
	fi
}
private_fix() {
	if [ -e "$1" ] && [ ! -O "$1" ]; then
		printf 'chown %s %s && chmod 700 %s' "$(id -un)" "$1" "$1"
	else
		printf 'chmod 700 %s' "$1"
	fi
}

# keep_count prints the number of files to keep that the setting value $1 gives, and fails unless
# it is a whole number of 1 or more: 00 would keep none. Ten digits or more could overflow.
keep_count() {
	case "$1" in
	"" | *[!0-9]* | ??????????*) return 1 ;;
	esac
	local keep=$((10#$1))
	if [ "$keep" -lt 1 ]; then
		return 1
	fi
	printf '%s' "$keep"
}

# device prints the filesystem the path $1 is on, or nothing when it cannot be read.
device() {
	df -P -- "$1" 2>/dev/null | awk 'NR == 2 { print $1 }' || true
}

# slack_alert posts "$2 on <host>: $3", or "$2 on <host>" without $3, to the Slack webhook in up to
# 3 attempts, and fails when none was posted; $1 is the job, for the log. $2 and $3 go into JSON as
# they are, so they hold fixed text and checked values only. The URL is a credential: curl reads it
# from its input, so it is in no argument list, and nothing here prints it.
slack_alert() {
	local url try text
	text="$2 on $(uname -n | tr -cd 'A-Za-z0-9._-')${3:+: $3}"
	url=$(compose_value CARDOUT_ALERT_SLACK_WEBHOOK)
	case "$url" in
	"") return 1 ;;
	*[[:space:]\"\\]*) url="" ;;
	https://*) ;;
	*) url="" ;;
	esac
	if [ -z "$url" ]; then
		echo "$1: CARDOUT_ALERT_SLACK_WEBHOOK is not an https:// URL, so no alert was sent" >&2
		return 1
	fi
	for try in 1 2 3; do
		if printf 'url = "%s"\n' "$url" | curl -fs -g --max-time 10 -o /dev/null --config - \
			-H "Content-Type: application/json" --data "{\"text\":\"$text\"}"; then
			return 0
		fi
		if [ "$try" -lt 3 ]; then
			sleep 5
		fi
	done
	echo "$1: could not post the alert to Slack" >&2
	return 1
}

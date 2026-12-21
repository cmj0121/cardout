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

# alert posts "$2 on <host>: $3", or "$2 on <host>" without $3, to every alert channel set: the
# Slack webhook CARDOUT_ALERT_SLACK_WEBHOOK, and Telegram's sendMessage with
# CARDOUT_ALERT_TELEGRAM_TOKEN and CARDOUT_ALERT_TELEGRAM_CHAT. $1 is the job, for the log, which
# gets a line for each channel that is set wrongly or did not post. It passes when one channel
# posted, and fails when none is set or none posted: a caller that owes the alert then retries it
# on every channel, while one that passes never retries the channel that failed. $2 and $3 go into
# JSON as they are, so they hold fixed text and checked values only.
alert() {
	local text slack token chat posted=1
	text="$2 on $(uname -n | tr -cd 'A-Za-z0-9._-')${3:+: $3}"
	slack=$(compose_value CARDOUT_ALERT_SLACK_WEBHOOK)
	token=$(compose_value CARDOUT_ALERT_TELEGRAM_TOKEN)
	chat=$(compose_value CARDOUT_ALERT_TELEGRAM_CHAT)
	if [ -n "$slack" ]; then
		case "$slack" in
		*[[:space:]\"\\]*) slack="" ;;
		https://*) ;;
		*) slack="" ;;
		esac
		if [ -z "$slack" ]; then
			echo "$1: CARDOUT_ALERT_SLACK_WEBHOOK is not an https:// URL, so no alert was sent to Slack" >&2
		elif alert_post "$slack" "{\"text\":\"$text\"}"; then
			posted=0
		else
			echo "$1: could not post the alert to Slack" >&2
		fi
	fi
	if [ -n "$token$chat" ]; then
		if [ -z "$token" ] || [ -z "$chat" ]; then
			echo "$1: CARDOUT_ALERT_TELEGRAM_TOKEN and CARDOUT_ALERT_TELEGRAM_CHAT must be set together, so no alert was sent to Telegram" >&2
		elif ! [[ "$token" =~ ^[0-9]+:[A-Za-z0-9_-]+$ ]]; then
			echo "$1: CARDOUT_ALERT_TELEGRAM_TOKEN is not a bot token, so no alert was sent to Telegram" >&2
		elif [[ "$chat" == *[[:space:][:cntrl:]\"\\]* ]]; then
			echo "$1: CARDOUT_ALERT_TELEGRAM_CHAT holds a blank, a quote or a backslash, so no alert was sent to Telegram" >&2
		elif alert_post "https://api.telegram.org/bot$token/sendMessage" "{\"chat_id\":\"$chat\",\"text\":\"$text\"}"; then
			posted=0
		else
			echo "$1: could not post the alert to Telegram" >&2
		fi
	fi
	return "$posted"
}

# alert_post posts the JSON $2 to the URL $1 in up to 3 attempts. The URL is a credential: curl
# reads it from its input, so it is in no argument list, and nothing here prints it.
alert_post() {
	local try
	for try in 1 2 3; do
		if printf 'url = "%s"\n' "$1" | curl -fs -g --max-time 10 -o /dev/null --config - \
			-H "Content-Type: application/json" --data "$2"; then
			return 0
		fi
		if [ "$try" -lt 3 ]; then
			sleep 5
		fi
	done
	return 1
}

# shellcheck shell=bash
# What compose.sh and backup.sh share: reading the settings and checking what they name. Both
# source it from the repository root, where .env is.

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

# dir_private passes when the directory $1 is not writable by its group or others, who could
# otherwise plant or replace the files make up and make rollback trust in it.
dir_private() {
	case "$(ls -ldL "$1" 2>/dev/null)" in
	?????w* | ????????w*) return 1 ;;
	esac
	return 0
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

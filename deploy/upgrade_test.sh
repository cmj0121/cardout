#!/bin/bash
# Tests deploy/upgrade.sh, mostly on a stub compose.sh that ends in the statuses a case gives, and
# then through the real one with the stub docker of compose_test.sh. No Docker is needed.
# shellcheck disable=SC2010,SC2012,SC2016,SC2034,SC2154 # names without blanks, code for later, the prelude's variables
set -euo pipefail

# The stubs, setup, fail and run_env are those compose_test.sh has before its first case.
src="$(cd "$(dirname "$0")" && pwd)"
if ! grep -qx "setup fresh" "$src/compose_test.sh"; then
	echo "upgrade_test: compose_test.sh has no line \"setup fresh\", its first case, up to which this takes the stubs" >&2
	exit 1
fi
prelude=$(mktemp)
sed '/^setup fresh$/,$d' "$src/compose_test.sh" >"$prelude"
# shellcheck source=/dev/null
. "$prelude"
rm -f "$prelude"

hook=https://hooks.example.com/services/T0/B0/s3cret
repo_name=ghcr.io/cmj0121/cardout

# begin is a deployment on release 0.1.0 with the files upgrade.sh uses.
begin() {
	setup "$1"
	cp "$src/upgrade.sh" "$repo/deploy/"
	state=$repo/cardout-data/deploy
	notice=$repo/cardout-data/notice/version
	pending=$state/upgrade
	mkdir -p "$state" "${notice%/*}" "$FAKE/notes" "$FAKE/all"
	echo "services: {}" >"$FAKE/all/all.yml"
	printf '%s\n' "CARDOUT_COMPOSE_FILE=$FAKE/all/all.yml" "CARDOUT_ALERT_SLACK_WEBHOOK=$hook" >"$repo/.env"
	chmod 600 "$repo/.env"
	echo "CARDOUT_IMAGE=$repo_name:0.1.0" >"$repo/.env.image"
	echo 8 >"$FAKE/ncpu" # docker info answers
}
# stubbed is begin with a compose.sh that notes its arguments in asked, runs the file during, and
# ends in the first status left in statuses, or 0.
stubbed() {
	begin "$1"
	cat >"$repo/deploy/compose.sh" <<'STUB'
#!/bin/bash
echo "$*" >>"$FAKE/asked"
[ ! -e "$FAKE/during" ] || . "$FAKE/during"
status=$(head -n 1 "$FAKE/statuses" 2>/dev/null)
sed 1d "$FAKE/statuses" >"$FAKE/left" 2>/dev/null && mv "$FAKE/left" "$FAKE/statuses"
exit "${status:-0}"
STUB
	: >"$FAKE/asked"
}
# upgrades runs upgrade.sh "$2..." as the unit does and wants the exit status $1.
upgrades() {
	local want=$1 rc=0
	shift
	run_env RUNTIME_DIRECTORY="$FAKE/notes" bash "$repo/deploy/upgrade.sh" "$@" || rc=$?
	[ "$rc" = "$want" ] || fail "upgrade.sh $*: want exit $want, got $rc: $(cat "$FAKE/out")"
	settled
}
# settled passes when no claim or temporary file is left, the pending file is private and nothing leaked.
settled() {
	! ls -d "$state"/notice.* "$state"/upgrade.* >/dev/null 2>&1 || fail "left in the state directory: $(ls "$state")"
	[ ! -f "$pending" ] || [ "$(ls -l "$pending" | cut -c1-10)" = "-rw-------" ] || fail "mode of the pending file"
	! grep -q s3cret "$FAKE/out" "$FAKE/alert-args" "$FAKE/telegram-args" 2>/dev/null || fail "a webhook URL or bot token leaked"
}
calls_are() { [ "$(tr '\n' ',' <"$FAKE/asked")" = "$1" ] || fail "want calls $1 got $(tr '\n' ',' <"$FAKE/asked")"; }
pending_is() { [ "$(cat "$pending" 2>/dev/null | xargs)" = "$1" ] || fail "want \"$1\" pending, got: $(cat "$pending" 2>/dev/null)"; }
# alerts_are wants $1 alerts so far, the last of them saying $2.
alerts_are() {
	local got=0
	[ ! -e "$FAKE/alert-tries" ] || got=$(wc -l <"$FAKE/alert-tries" | tr -d ' ')
	[ "$got" = "$1" ] || fail "want $1 alerts, got $got: $(cat "$FAKE/out")"
	[ "$1" = 0 ] || grep -qE "^\{\"text\":\"CardOut upgrade failed on [A-Za-z0-9._-]*: .*$2" "$FAKE/alert-args" ||
		fail "no alert \"$2\": $(cat "$FAKE/alert-args")"
}
says() { grep -q -- "$1" "$FAKE/out" || fail "does not say \"$1\": $(cat "$FAKE/out")"; }
# until_true waits up to 10 seconds for the command given.
until_true() {
	local n
	for ((n = 0; n < 200; n++)); do
		! "$@" || return 0
		/bin/sleep 0.05
	done
	fail "never true: $*"
}

stubbed nothing
upgrades 0
calls_are ""
[ ! -s "$FAKE/out" ] || fail "not silent: $(cat "$FAKE/out")"

# What each status of compose.sh upgrade does to the pending version.
while IFS='|' read -r status want left alerts text; do
	stubbed "status-$status"
	echo 0.1.1 >"$notice"
	echo "$status" >"$FAKE/statuses"
	upgrades "$want"
	calls_are "upgrade 0.1.1,"
	pending_is "$left"
	alerts_are "$alerts" "$text"
	[ ! -e "$notice" ] || fail "the notice stayed"
done <<'CASES'
0|0||0|
3|0||0|
5|79||1|version 0\.1\.1 did not become ready
6|79|version=0.1.1 tries=1|1|nothing serves
75|75|version=0.1.1 tries=0|0|
1|75|version=0.1.1 tries=1|0|
143|75|version=0.1.1 tries=1|0|
CASES

# An upgrade that worked is told once, outside what is owed: news that cannot be posted is lost.
stubbed news
echo 0.1.1 >"$notice"
upgrades 0
[ "$(grep -c '"CardOut upgraded 0.1.0 -> 0.1.1 on [A-Za-z0-9._-]*"' "$FAKE/info" 2>/dev/null)" = 1 ] ||
	fail "no news of the upgrade: $(cat "$FAKE/info" 2>/dev/null)"
alerts_are 0
stubbed news-lost
touch "$FAKE/info-fail"
echo 0.1.1 >"$notice"
upgrades 0
[ "$(wc -l <"$FAKE/info" | tr -d ' ')" = 3 ] || fail "want 3 tries, got: $(cat "$FAKE/info" 2>/dev/null)"
ls "$state" "$FAKE/notes" | grep -q "owed\|told" && fail "the news was noted: $(ls "$state" "$FAKE/notes")"
rm "$FAKE/info-fail"
upgrades 0
[ "$(wc -l <"$FAKE/info" | tr -d ' ')" = 3 ] || fail "the news was posted again"
alerts_are 0

# A temporary fault is tried 5 times, alerts once, and waits for retry; a held lock is no try.
stubbed tries
echo 0.1.1 >"$notice"
printf '%s\n' 1 75 1 75 127 1 >"$FAKE/statuses"
for n in 1 1 2 2 3 4; do
	upgrades 75
	pending_is "version=0.1.1 tries=$n"
done
alerts_are 0
echo 1 >"$FAKE/statuses"
upgrades 79
alerts_are 1 "the upgrade to 0\.1\.1 failed 5 times"
: >"$FAKE/asked"
echo 0.1.1 >"$notice" # the same version is left as it is
upgrades 0
says "0.1.1 failed 5 times; run deploy/upgrade.sh retry"
calls_are ""
pending_is "version=0.1.1 tries=5"
alerts_are 1 ""
echo 1 >"$FAKE/statuses"
upgrades 75 retry
pending_is "version=0.1.1 tries=1"
upgrades 0 retry
calls_are "upgrade 0.1.1,upgrade 0.1.1,"
pending_is ""
upgrades 0 retry
says "no version is waiting"

# Status 6 alerts once for a version, again for the next one or after retry, and the 5th try says that it was the last.
stubbed down
echo 0.1.1 >"$notice"
printf '%s\n' 6 6 6 6 6 6 6 >"$FAKE/statuses"
upgrades 79
for n in 2 3 4; do
	upgrades 75
	pending_is "version=0.1.1 tries=$n"
done
alerts_are 1 ""
upgrades 79
alerts_are 2 "failed 5 times"
echo 0.1.2 >"$notice"
upgrades 79
alerts_are 3 "upgrade to 0\.1\.2 failed and nothing serves"
upgrades 79 retry
alerts_are 4 ""
stubbed down-last
printf '%s\n' version=0.1.1 tries=4 >"$pending"
chmod 600 "$pending"
echo 6 >"$FAKE/statuses"
upgrades 79
alerts_are 1 "nothing serves .*not tried again"
# What could not be posted is owed: after any failure while Slack is away, one alert for it is posted
# once Slack is back, however many runs there are before and after, and whatever was installed since.
attempt() { run_env RUNTIME_DIRECTORY="$FAKE/notes" bash "$repo/deploy/upgrade.sh" "$@" 2>/dev/null || true; }
give() {
	printf '%s\n' version=0.1.1 "tries=$1" >"$pending"
	chmod 600 "$pending"
}
while IFS='|' read -r what how text; do
	stubbed "owed-$what"
	touch "$FAKE/alert-fail"
	echo 6 >"$FAKE/statuses"
	first=""
	case "$what" in
	bad) echo 5 >"$FAKE/statuses" && echo 0.1.1 >"$notice" ;;
	gave-up) echo 1 >"$FAKE/statuses" && give 4 ;;
	down) echo 0.1.1 >"$notice" ;;
	down-last) give 4 ;;
	killed-last) give 4 && echo 'kill -KILL "$PPID"' >"$FAKE/during" ;;
	boot | stuck | stuck-down)
		echo op=up >"$state/switch"
		echo 'echo stuck=1 >>cardout-data/deploy/switch' >"$FAKE/during"
		[ "$what" != boot ] || first=recover
		[ "$what" != stuck-down ] || { : >"$state/switch" && rm "$state/switch" && give 0; }
		;;
	stuck-before) echo stuck=1 >"$state/switch" ;;
	malformed) echo EVIL >"$notice" ;;
	damaged) echo EVIL >"$pending" ;;
	unclaimed)
		[ "$(id -u)" != 0 ] || continue
		echo 0.1.1 >"$notice" && chmod 500 "$state"
		;;
	not-shared) echo "CARDOUT_ALERT_SLACK_WEBHOOK=$hook" >"$repo/.env" ;;
	died | recover-died) first=alert ;;
	esac
	if [ "$what" = recover-died ]; then
		run_env SERVICE_RESULT=timeout bash "$repo/deploy/upgrade.sh" alert || true
	else
		attempt $first
	fi
	rm -f "$FAKE/during"
	[ "$how" != gone ] || rm -f "$state/switch"
	attempt
	attempt
	rm -f "$FAKE/alert-fail" "$FAKE/alert-tries"
	# as after the minutes the alert unit is given
	for file in "$state"/owed.died* "$FAKE"/notes/owed.died*; do [ ! -e "$file" ] || touch -t 202601010000 "$file"; done
	for n in 1 2 3; do attempt; done
	alerts_are 1 "$text"
	chmod 700 "$state"
	! ls "$state"/owed.* "$FAKE"/notes/owed.* >/dev/null 2>&1 || fail "still owed: $(ls "$state" "$FAKE/notes")"
done <<'CASES'
bad||version 0\.1\.1 did not become ready
gave-up||0\.1\.1 failed 5 times
down||0\.1\.1 failed and nothing serves
down-last||nothing serves .*not tried again
killed-last||0\.1\.1 failed 5 times
boot||cut short could not be finished
boot|gone|cut short could not be finished
stuck||cut short could not be finished
stuck-down||0\.1\.1 failed and nothing serves
stuck-before||cut short could not be finished
malformed||names no version
damaged||was damaged and is removed
unclaimed||could not be moved
not-shared||CARDOUT_COMPOSE_FILE is not set
died||the job did not finish; see the journal of cardout-upgrade
recover-died||the job did not finish; see the journal of cardout-recover
CASES

# Slack comes back within the run: the alert that nothing serves is owed, and says so of the switch too.
stubbed owed-covers
echo 0.1.1 >"$notice"
echo 'echo stuck=1 >cardout-data/deploy/switch' >"$FAKE/during"
echo 6 >"$FAKE/statuses"
echo 3 >"$FAKE/alert-fail"
upgrades 79
alerts_are 3 "nothing serves"

# The statuses of such runs: 79 while an alert is owed, so that the alert unit sends none, and then
# as without it. The owed file holds no more than a keyword and a version.
stubbed owed-status
echo 5 >"$FAKE/statuses"
echo 0.1.1 >"$notice"
touch "$FAKE/alert-fail"
upgrades 79
[ "$(ls -l "$state/owed.bad.0.1.1" | cut -c1-10)" = "-rw-------" ] && [ ! -s "$state/owed.bad.0.1.1" ] || fail "owed: $(ls -l "$state")"
upgrades 79
rm "$FAKE/alert-fail"
upgrades 79
upgrades 0
# Several are owed at once: the worst is posted first, none is lost, and there is an end to them.
stubbed owed-several
for n in 1 2 3 4 5 6 7 8 9; do touch "$state/owed.bad.0.1.$n"; done
touch "$state/owed.down.0.1.1" "$state/owed.bad.EVIL" "$state/owed.bad" "$state/owed.EVIL" "$state/owed.recover.x"
touch "$FAKE/alert-fail"
echo 0.1.20 >"$notice"
echo 5 >"$FAKE/statuses"
upgrades 1 # neither posted nor owed, so the alert unit tries
[ ! -e "$state/owed.bad.0.1.20" ] || fail "no limit to what is owed"
grep -q "0\.1\.20 did not" "$FAKE/alert-args" || fail "not even tried"
echo 1 >"$FAKE/alert-fail"
rm "$FAKE/alert-tries"
mkdir "$FAKE/bin"
cat >"$FAKE/bin/curl" <<CURL
#!/bin/bash
echo "\$*" >>"\$FAKE/posts"
exec "$work/stub/curl" "\$@"
CURL
chmod +x "$FAKE/bin/curl"
run_env PATH="$FAKE/bin:$work/stub:/usr/bin:/bin" bash "$repo/deploy/upgrade.sh" || true
head -n 1 "$FAKE/posts" | grep -q "0\.1\.1 failed and nothing serves" || fail "the worst is not first: $(cat "$FAKE/posts")"
[ "$(sort -u "$FAKE/posts" | wc -l | tr -d ' ')" = 10 ] || fail "lost some: $(cat "$FAKE/posts")"
! grep -q EVIL "$FAKE/posts" "$FAKE/out" || fail "used a name it did not write"
# Without a webhook nothing is owed.
stubbed owed-nothing
echo "CARDOUT_COMPOSE_FILE=$FAKE/all/all.yml" >"$repo/.env"
echo 0.1.1 >"$notice"
echo 5 >"$FAKE/statuses"
upgrades 1
! ls "$state"/owed.* "$state"/told.* >/dev/null 2>&1 || fail "left: $(ls "$state")"
upgrades 0

# A stuck journal is told also when the run is being stopped.
stubbed stuck-stopped
echo op=up >"$state/switch"
echo 'echo stuck=1 >>cardout-data/deploy/switch; kill -TERM "$PPID"; trap "" TERM; /bin/sleep 0.2' >"$FAKE/during"
echo 6 >"$FAKE/statuses"
upgrades 79
alerts_are 1 "cut short could not be finished"

# The state directory cannot be written any more: status 6 alerts, once, and with no count to keep
# the version is not tried again and again.
if [ "$(id -u)" != 0 ]; then
	stubbed unwritable-down
	echo 0.1.1 >"$notice"
	echo 'chmod 500 cardout-data/deploy' >"$FAKE/during"
	printf '%s\n' 6 6 6 6 >"$FAKE/statuses"
	upgrades 79
	alerts_are 1 "0\.1\.1 failed and nothing serves"
	for n in 1 2 3; do upgrades 79; done
	calls_are "upgrade 0.1.1,"
	alerts_are 2 "could not write the state directory"
	chmod 700 "$state"
fi

# A run ended by SIGKILL counts as a try.
stubbed killed
echo 0.1.1 >"$notice"
echo 'kill -KILL "$PPID"' >"$FAKE/during"
for n in 1 2 3 4 5; do
	attempt
	pending_is "version=0.1.1 tries=$n"
done
attempt
calls_are "upgrade 0.1.1,upgrade 0.1.1,upgrade 0.1.1,upgrade 0.1.1,upgrade 0.1.1,"
alerts_are 1 "failed 5 times"

# Malformed notices that keep coming alert once, again after a valid one or a day.
stubbed malformed-again
for n in 1 2 3; do
	echo EVIL >"$notice"
	upgrades 79
done
alerts_are 1 "names no version"
touch -t 202601010000 "$state/told.malformed"
echo EVIL >"$notice"
upgrades 79
alerts_are 2 ""
echo 0.1.1 >"$notice"
upgrades 0
echo EVIL >"$notice"
upgrades 79
alerts_are 3 ""

# A damaged file that cannot be removed is a fault of the state directory, told once, and not a removal.
stubbed damaged-stays
mkdir "$pending"
touch "$pending/x"
upgrades 79
upgrades 79
calls_are ""
alerts_are 1 "could not write the state directory"
! grep -q "is removed" "$FAKE/out" || fail "says it removed it"

# A job that dies at once, again and again, alerts once until one gets to its end.
stubbed dies
for n in 1 2; do run_env bash "$repo/deploy/upgrade.sh" alert || fail "exit $?"; done
alerts_are 1 "did not finish"
upgrades 0
run_env bash "$repo/deploy/upgrade.sh" alert || fail "exit $?"
alerts_are 2 ""

# The alert unit posts that a job died, so a run at the same time leaves it alone for a while.
stubbed died-young
touch "$state/owed.died"
upgrades 79
alerts_are 0
touch -t 202601010000 "$state/owed.died"
upgrades 79
alerts_are 1 "did not finish"

# A job stopped every time, as by its time limit, alerts once.
stubbed died-stopped
echo 0.1.1 >"$notice"
echo 'kill -TERM "$PPID"' >"$FAKE/during"
for n in 1 2 3; do
	echo 143 >"$FAKE/statuses"
	upgrades 75
	run_env MONITOR_EXIT_STATUS=75 bash "$repo/deploy/upgrade.sh" alert || fail "exit $?"
done
alerts_are 1 "did not finish"

# After retry an old alert that is still owed does not stand for the next give-up.
stubbed retry-owed
give 4
touch "$FAKE/alert-fail"
echo 1 >"$FAKE/statuses"
attempt
[ -e "$state/owed.gaveup.0.1.1" ] || fail "nothing owed"
echo 1 >"$FAKE/statuses"
attempt retry
[ ! -e "$state/owed.gaveup.0.1.1" ] || fail "still owed after retry"
rm "$FAKE/alert-fail" "$FAKE/alert-tries"
printf '%s\n' 1 1 1 1 >"$FAKE/statuses"
for n in 2 3 4 5; do attempt; done
pending_is "version=0.1.1 tries=5"
alerts_are 1 "0\.1\.1 failed 5 times"

# A version that was given up is dropped once the saved one is as new, compared as numbers.
for saved in 0.1.9 0.1.10 0.1.11 0.2.0; do
	stubbed "reached-$saved"
	printf '%s\n' version=0.1.10 tries=5 >"$pending"
	touch "$state/told.gaveup.0.1.10"
	chmod 600 "$pending"
	echo "CARDOUT_IMAGE=$repo_name:$saved" >"$repo/.env.image"
	upgrades 0
	calls_are ""
	if [ "$saved" = 0.1.9 ]; then pending_is "version=0.1.10 tries=5"; else pending_is ""; fi
done

# An older notice, compared as numbers, does not replace a version that has tries left. A newer one
# does, and so does any once they are used up, as the release may have been withdrawn.
while IFS='|' read -r tries text want left; do
	stubbed "replaces-$tries-$text"
	printf '%s\n' version=0.1.10 "tries=$tries" >"$pending"
	[ "$tries" != 5 ] || touch "$state/told.gaveup.0.1.10"
	chmod 600 "$pending"
	echo "$text" >"$notice"
	echo 1 >"$FAKE/statuses"
	upgrades 75
	calls_are "upgrade $want,"
	pending_is "version=$want tries=$left"
	alerts_are 0
	[ ! -e "$notice" ] || fail "the notice stayed"
	[ "$want" = "$text" ] || says "$text is older than 0.1.10"
done <<'CASES'
0|0.1.9|0.1.10|1
3|0.1.9|0.1.10|4
3|0.1.10|0.1.10|4
3|0.1.11|0.1.11|1
5|0.1.9|0.1.9|1
5|0.1.11|0.1.11|1
CASES
# The 5th try is the boundary: an older notice is ignored before it, and taken after it.
stubbed replaces-boundary
printf '%s\n' version=0.1.10 tries=4 >"$pending"
chmod 600 "$pending"
echo 0.1.9 >"$notice"
echo 1 >"$FAKE/statuses"
upgrades 79
calls_are "upgrade 0.1.10,"
pending_is "version=0.1.10 tries=5"
echo 0.1.9 >"$notice"
upgrades 0
calls_are "upgrade 0.1.10,upgrade 0.1.9,"
pending_is ""

# No webhook: the log warns and the job ends as failed.
stubbed no-webhook
echo "CARDOUT_COMPOSE_FILE=$FAKE/all/all.yml" >"$repo/.env"
echo 0.1.1 >"$notice"
echo 5 >"$FAKE/statuses"
upgrades 1
says "warning: neither CARDOUT_ALERT_SLACK_WEBHOOK nor CARDOUT_ALERT_TELEGRAM_TOKEN with CARDOUT_ALERT_TELEGRAM_CHAT is set"
says "version 0.1.1 did not become ready"

# Telegram alone gets the alerts and the news, with the bot token in curl's input alone.
# telegram_env writes an .env with Telegram's settings and the lines given.
telegram_env() {
	printf '%s\n' "CARDOUT_COMPOSE_FILE=$FAKE/all/all.yml" "CARDOUT_ALERT_TELEGRAM_TOKEN=123:s3cret" \
		"CARDOUT_ALERT_TELEGRAM_CHAT=@ops" "$@" >"$repo/.env"
}
# telegrammed wants Telegram's last post to say $1.
telegrammed() {
	grep -qE "^\{\"chat_id\":\"@ops\",\"text\":\"$1" "$FAKE/telegram-args" 2>/dev/null ||
		fail "no Telegram post \"$1\": $(cat "$FAKE/telegram-args" "$FAKE/out" 2>&1)"
	grep -qxF 'url = "https://api.telegram.org/bot123:s3cret/sendMessage"' "$FAKE/telegram-config" ||
		fail "the Telegram post went elsewhere: $(cat "$FAKE/telegram-config")"
}
stubbed telegram
telegram_env
echo 0.1.1 >"$notice"
echo 5 >"$FAKE/statuses"
upgrades 79
telegrammed "CardOut upgrade failed on [A-Za-z0-9._-]*: version 0\.1\.1 did not become ready"
alerts_are 0
! ls "$state"/owed.* >/dev/null 2>&1 || fail "owed after Telegram took it: $(ls "$state")"
stubbed telegram-news
telegram_env
echo 0.1.1 >"$notice"
upgrades 0
telegrammed "CardOut upgraded 0\.1\.0 -> 0\.1\.1 on "

# With both channels each gets the alert; when one of them fails, the other one taking it is
# enough, and it is not owed or posted again.
for failing in "" alert telegram; do
	stubbed "both-channels-$failing"
	telegram_env "CARDOUT_ALERT_SLACK_WEBHOOK=$hook"
	[ -z "$failing" ] || touch "$FAKE/$failing-fail"
	echo 0.1.1 >"$notice"
	echo 5 >"$FAKE/statuses"
	upgrades 79
	telegrammed "CardOut upgrade failed on [A-Za-z0-9._-]*: version 0\.1\.1 did not become ready"
	[ "$failing" = alert ] || alerts_are 1 "version 0\.1\.1 did not become ready"
	[ -z "$failing" ] || [ "$(wc -l <"$FAKE/$failing-tries" | tr -d ' ')" = 3 ] || fail "want 3 tries of $failing"
	case "$failing" in
	alert) says "could not post the alert to Slack" ;;
	telegram) says "could not post the alert to Telegram" ;;
	esac
	! ls "$state"/owed.* >/dev/null 2>&1 || fail "owed after one channel took it: $(ls "$state")"
	rm -f "$FAKE/alert-fail" "$FAKE/telegram-fail"
	tries=$(cat "$FAKE/alert-tries" "$FAKE/telegram-tries" | wc -l)
	upgrades 0
	[ "$(cat "$FAKE/alert-tries" "$FAKE/telegram-tries" | wc -l)" = "$tries" ] || fail "posted again"
done

# A Telegram setting that is wrong, or alone, is named and nothing goes to Telegram.
while IFS='|' read -r name token chat var; do
	stubbed "telegram-bad-$name"
	printf '%s\n' "CARDOUT_COMPOSE_FILE=$FAKE/all/all.yml" "CARDOUT_ALERT_SLACK_WEBHOOK=$hook" \
		"CARDOUT_ALERT_TELEGRAM_TOKEN=$token" "CARDOUT_ALERT_TELEGRAM_CHAT=$chat" >"$repo/.env"
	echo 0.1.1 >"$notice"
	echo 5 >"$FAKE/statuses"
	upgrades 79
	[ ! -e "$FAKE/telegram-args" ] || fail "posted to Telegram: $(cat "$FAKE/telegram-args")"
	says "upgrade: $var.*no alert was sent to Telegram"
	alerts_are 1 "version 0\.1\.1 did not become ready"
done <<'CASES'
alone|123:s3cret||CARDOUT_ALERT_TELEGRAM_TOKEN and CARDOUT_ALERT_TELEGRAM_CHAT
token|s3cret|@ops|CARDOUT_ALERT_TELEGRAM_TOKEN
chat|123:s3cret|"@ops x"|CARDOUT_ALERT_TELEGRAM_CHAT
CASES

# Any notice but X.Y.Z is dropped, alerted and never printed, and leaves the pending version.
malformed() {
	printf '%s\n' version=0.1.2 tries=1 >"$pending"
	chmod 600 "$pending"
	upgrades 79
	calls_are "upgrade 0.1.2,"
	alerts_are 1 "a notice that names no version"
	[ ! -e "$notice" ] && [ ! -L "$notice" ] || fail "the notice stayed"
	[ ! -e "$FAKE/pwned" ] || fail "the notice was run"
	! grep -qE "EVIL|pwned|0\.1\.1|binary" "$FAKE/out" "$FAKE/alert-args" "$FAKE/asked" || fail "the notice was printed: $(cat "$FAKE/out")"
}
n=0
for text in "" v0.1.1 0.1 0.1.1.1 0.1.01 0.1.100000 " 0.1.1" "0.1.1 " "0.1.1-EVIL" '0.1.1\n\n' '0.1.1\nEVIL' '0.1\0.1' '0.1.1\0' '0.1.1\r\n' \
	'-n' '../../EVIL' '$(touch $FAKE/pwned)' 'a[$(touch $FAKE/pwned)]' '\377\376'; do
	n=$((n + 1))
	stubbed "malformed-$n"
	# shellcheck disable=SC2059 # the escapes make the bytes
	printf -- "$text" >"$notice"
	malformed
done
for type in directory fifo symlink dangling large unreadable; do
	stubbed "malformed-$type"
	case "$type" in
	directory) mkdir "$notice" && echo EVIL >"$notice/version" ;;
	fifo) mkfifo "$notice" ;;
	symlink) echo 0.1.1 >"$FAKE/elsewhere" && ln -s "$FAKE/elsewhere" "$notice" ;;
	dangling) ln -s "$FAKE/nowhere" "$notice" ;;
	large) { printf '0.1.1\n%070d' 0 && head -c 3000000 /dev/zero; } >"$notice" ;;
	unreadable)
		[ "$(id -u)" != 0 ] || continue
		echo 0.1.1 >"$notice" && chmod 000 "$notice"
		;;
	esac
	malformed
	[ "$type" != symlink ] || [ "$(cat "$FAKE/elsewhere")" = 0.1.1 ] || fail "the target was touched"
done
# A directory that is filled again while it is removed never holds the run: what is in it is removed
# without recursion, and what is left stays for the operator, alerted once.
stubbed malformed-deep
mkdir -p "$notice/sub"
echo EVIL >"$notice/version"
echo EVIL >"$notice/sub/x"
for n in 1 2; do
	rc=0
	run_env RUNTIME_DIRECTORY="$FAKE/notes" bash "$repo/deploy/upgrade.sh" || rc=$?
	[ "$rc" = 79 ] || fail "exit $rc: $(cat "$FAKE/out")"
done
alerts_are 1 "a notice that names no version"
ls "$state"/notice.*/version/sub/x >/dev/null 2>&1 || fail "removed with recursion: $(ls -R "$state")"
[ ! -e "$notice" ] || fail "the notice stayed"

# A notice that arrives during a run is tried by it, and one for the version just tried is not.
stubbed arrives
echo 0.1.1 >"$notice"
echo 1 >"$FAKE/statuses"
echo 'case "$*" in "upgrade 0.1.1") echo 0.1.2 >cardout-data/notice/version ;; esac' >"$FAKE/during"
upgrades 0
calls_are "upgrade 0.1.1,upgrade 0.1.2,"
pending_is ""
stubbed arrives-again
echo 0.1.1 >"$notice"
echo 1 >"$FAKE/statuses"
echo 'echo 0.1.1 >cardout-data/notice/version' >"$FAKE/during"
upgrades 75
calls_are "upgrade 0.1.1,"
pending_is "version=0.1.1 tries=1"

# Notices that never stop: the run ends and leaves the last one for the next run.
stubbed endless
echo 0.1.1 >"$notice"
echo 'echo "0.1.$(($(wc -l <"$FAKE/asked") + 1))" >cardout-data/notice/version' >"$FAKE/during"
upgrades 0
[ "$(wc -l <"$FAKE/asked" | tr -d ' ')" = 5 ] && [ -e "$notice" ] || fail "calls: $(cat "$FAKE/asked")"

# A notice that cannot be claimed stays, is alerted once, and is taken once it can be.
if [ "$(id -u)" != 0 ]; then
	stubbed unclaimed
	echo 0.1.1 >"$notice"
	chmod 500 "$state"
	upgrades 79
	upgrades 79
	alerts_are 1 "a notice could not be moved"
	[ -e "$notice" ] || fail "the notice was lost"
	chmod 700 "$state"
	upgrades 0
	calls_are "upgrade 0.1.1,"
	[ ! -e "$FAKE/notes/told.claim" ] || fail "the next time would not alert"
fi
# Between filesystems mv would copy what the container wrote: the devices tell, not the names df gives.
stubbed other-filesystem
mkdir "$FAKE/bin"
printf '#!/bin/sh\nfor last; do :; done\ncase "$last" in */notice) echo 1 ;; *) echo 2 ;; esac\n' >"$FAKE/bin/stat"
printf '#!/bin/sh\nprintf "Filesystem\\nsame x\\n"\n' >"$FAKE/bin/df"
chmod +x "$FAKE/bin/stat" "$FAKE/bin/df"
echo 0.1.1 >"$notice"
rc=0
run_env PATH="$FAKE/bin:$work/stub:/usr/bin:/bin" bash "$repo/deploy/upgrade.sh" || rc=$?
[ "$rc" = 79 ] && [ -e "$notice" ] || fail "claimed across filesystems: exit $rc"
alerts_are 1 "a notice could not be moved"
# Where the devices agree and the rename still cannot be done, as across a bind mount, the claim fails
# and nothing is copied: with mv --no-copy where mv has it, else with rename(2) itself.
for how in no-copy rename; do
	stubbed "claim-$how"
	mkdir "$FAKE/bin"
	cat >"$FAKE/bin/mv" <<'MV'
#!/bin/bash
case "$*" in
--help) [ ! -e "$FAKE/mv-no-copy" ] || echo "  --no-copy  do not copy if renaming fails" && exit 0 ;;
*--no-copy*) exit 1 ;;
esac
for last; do :; done
cp "${@: -2:1}" "$last" && rm -f "${@: -2:1}" && touch "$FAKE/copied"
MV
	printf '#!/bin/bash\ncase "$*" in *rename*) exit 1 ;; esac\nexec /usr/bin/perl "$@"\n' >"$FAKE/bin/perl"
	chmod +x "$FAKE/bin/mv" "$FAKE/bin/perl"
	[ "$how" != no-copy ] || touch "$FAKE/mv-no-copy"
	echo 0.1.1 >"$notice"
	rc=0
	run_env PATH="$FAKE/bin:$work/stub:/usr/bin:/bin" bash "$repo/deploy/upgrade.sh" || rc=$?
	[ "$rc" = 79 ] && [ -e "$notice" ] && [ ! -e "$FAKE/copied" ] || fail "claimed by a copy: exit $rc: $(cat "$FAKE/out")"
	alerts_are 1 "a notice could not be moved"
	calls_are ""
done

# Killed between the claim and the pending file, a run leaves the version to the next one; a newer notice wins.
stubbed claim-left
mkdir "$state/notice.aB3dE6"
echo 0.1.1 >"$state/notice.aB3dE6/version"
upgrades 0
calls_are "upgrade 0.1.1,"
stubbed claim-left-older
mkdir "$state/notice.zzzzzz"
echo 0.1.1 >"$state/notice.zzzzzz/version"
echo 0.1.2 >"$notice"
upgrades 0
calls_are "upgrade 0.1.2,"
stubbed unnoted
echo 0.1.1 >"$notice"
mkdir "$FAKE/bin"
printf '#!/bin/sh\ncase "$*" in */upgrade) exit 1 ;; esac\nexec /bin/mv "$@"\n' >"$FAKE/bin/mv"
chmod +x "$FAKE/bin/mv"
rc=0
run_env PATH="$FAKE/bin:$work/stub:/usr/bin:/bin" bash "$repo/deploy/upgrade.sh" || rc=$?
[ "$rc" = 79 ] || fail "exit $rc: $(cat "$FAKE/out")"
calls_are ""
upgrades 0
calls_are "upgrade 0.1.1,"

# A pending file this script did not write is not used.
n=0
for lines in "version=0.1.1;x tries=0" "version=../x tries=0" "version=0.1.1 tries=6" "version=0.1.1 tries=a[0]" "version=0.1.1" "tries=0"; do
	n=$((n + 1))
	stubbed "damaged-$n"
	tr ' ' '\n' <<<"$lines" >"$pending"
	chmod 600 "$pending"
	upgrades 79
	calls_are ""
	pending_is ""
	alerts_are 1 "was damaged and is removed"
done
stubbed damaged-symlink
printf '%s\n' version=0.1.1 tries=0 >"$FAKE/elsewhere"
ln -s "$FAKE/elsewhere" "$pending"
upgrades 79
calls_are ""
[ -e "$FAKE/elsewhere" ] || fail "the target was removed"

# Without what it needs it says so, once, and changes nothing.
for wrong in "not-shared|CARDOUT_COMPOSE_FILE is not set" "not-private|belongs to another user or is writable by other users; chown it to the user the job runs as and chmod 700 it"; do
	stubbed "${wrong%%|*}"
	echo 0.1.1 >"$notice"
	case "$wrong" in
	not-shared*) echo "CARDOUT_ALERT_SLACK_WEBHOOK=$hook" >"$repo/.env" ;;
	not-private*) chmod 770 "$state" ;;
	esac
	upgrades 79
	upgrades 79
	says "${wrong#*|}"
	alerts_are 1 "${wrong#*|}"
	calls_are ""
	[ -e "$notice" ] || fail "the notice was lost"
done
stubbed recover-not-shared
echo "CARDOUT_ALERT_SLACK_WEBHOOK=$hook" >"$repo/.env"
upgrades 79 recover
alerts_are 1 "CARDOUT_COMPOSE_FILE is not set"
stubbed usage
upgrades 2 nonsense

# An unfinished switch is recovered first, unless it is marked stuck.
stubbed recovers
echo op=up >"$state/switch"
echo 0.1.1 >"$notice"
upgrades 0
calls_are "recover,upgrade 0.1.1,"
stubbed recovers-stuck
printf '%s\n' op=up stuck=1 >"$state/switch"
upgrades 79 # nobody was told
upgrades 0
alerts_are 1 "cut short could not be finished"
calls_are ""
upgrades 0 recover
calls_are "recover,"
# Failing that alerts once, again after it worked; a held lock is no failure, and a try counts it for a version.
stubbed recovers-not
echo op=up >"$state/switch"
printf '%s\n' 75 1 1 0 1 >"$FAKE/statuses"
upgrades 0
alerts_are 0
upgrades 79
upgrades 79
alerts_are 1 "cut short could not be finished"
upgrades 0
upgrades 79
alerts_are 2 ""
stubbed recovers-not-pending
echo op=up >"$state/switch"
echo 0.1.1 >"$notice"
printf '%s\n' 1 1 1 1 1 1 1 1 6 6 6 >"$FAKE/statuses"
for n in 1 2 3 4; do upgrades 75; done
alerts_are 0
upgrades 79
alerts_are 1 "nothing serves .*not tried again"
upgrades 79
alerts_are 1 ""

# At boot: nothing without a journal, not even Docker is asked, and an alert when it fails.
stubbed boot-nothing
upgrades 0 recover
calls_are ""
[ ! -s "$FAKE/out" ] && [ ! -s "$FAKE/log" ] || fail "not silent: $(cat "$FAKE/out" "$FAKE/log")"
for status in 1 6 75; do
	stubbed "boot-fails-$status"
	echo op=up >"$state/switch"
	echo "$status" >"$FAKE/statuses"
	upgrades 79 recover
	calls_are "recover,"
	alerts_are 1 "cut short could not be finished"
done
# Docker that is not up yet is waited for; when it never is, compose.sh is not run, as it would mark the journal stuck.
stubbed boot-docker-late
echo op=up >"$state/switch"
rm "$FAKE/ncpu"
mkdir "$FAKE/bin"
printf '#!/bin/sh\necho 8 >"$FAKE/ncpu"\n' >"$FAKE/bin/sleep"
chmod +x "$FAKE/bin/sleep"
run_env PATH="$FAKE/bin:$work/stub:/usr/bin:/bin" bash "$repo/deploy/upgrade.sh" recover || fail "exit $?: $(cat "$FAKE/out")"
calls_are "recover,"
for how in recover ""; do
	stubbed "boot-docker-down-$how"
	echo op=up >"$state/switch"
	[ -n "$how" ] || echo 0.1.1 >"$notice"
	rm "$FAKE/ncpu"
	# shellcheck disable=SC2086
	upgrades 79 $how
	calls_are ""
	says "Docker does not answer"
	alerts_are 1 "cut short could not be finished"
	[ -n "$how" ] || pending_is "version=0.1.1 tries=0"
done

# upgrade.sh alert, which systemd runs when a job failed, is quiet when the job alerted itself, and
# at the end of cardout-recover.service also when that went well.
while IFS='|' read -r settings unit; do
	stubbed "alert-$settings"
	# shellcheck disable=SC2086
	run_env $settings bash "$repo/deploy/upgrade.sh" alert || fail "exit $?: $(cat "$FAKE/out")"
	if [ -z "$unit" ]; then alerts_are 0; else alerts_are 1 "see the journal of cardout-$unit\.service"; fi
done <<'CASES'
A=b|upgrade
MONITOR_EXIT_STATUS=1|upgrade
MONITOR_EXIT_STATUS=79|
SERVICE_RESULT=success EXIT_STATUS=0|
SERVICE_RESULT=exit-code EXIT_STATUS=79|
SERVICE_RESULT=exit-code EXIT_STATUS=1|recover
SERVICE_RESULT=timeout EXIT_STATUS=TERM|recover
CASES

# TERM and INT reach compose.sh, also a second time, and its real end and status count.
signals_are() { [ "$(cat "$FAKE/signals" 2>/dev/null | wc -l | tr -d ' ')" = "$1" ]; }
for signal in TERM INT; do
	for status in 0 1 143; do
		stubbed "signal-$signal-$status"
		echo 0.1.1 >"$notice"
		echo "$status" >"$FAKE/statuses"
		cat >"$FAKE/during" <<'DURING'
trap 'echo x >>"$FAKE/signals"' TERM
echo 0.1.2 >cardout-data/notice/version
touch "$FAKE/started"
while [ ! -e "$FAKE/go" ]; do /bin/sleep 0.05; done
DURING
		# bash starts a background command deaf to INT, which perl undoes
		run_env perl -e '$SIG{INT} = "DEFAULT"; open(F, ">", shift); print F $$; close F; exec @ARGV' \
			"$FAKE/pid" bash "$repo/deploy/upgrade.sh" &
		runner=$!
		until_true test -e "$FAKE/started"
		for n in 1 2; do
			kill -"$signal" "$(cat "$FAKE/pid")" 2>/dev/null || true
			until_true signals_are "$n"
		done
		/bin/sleep 0.1
		kill -0 "$(cat "$FAKE/pid")" 2>/dev/null || fail "did not wait for compose.sh"
		touch "$FAKE/go"
		rc=0
		wait "$runner" || rc=$?
		calls_are "upgrade 0.1.1,"
		[ "$(cat "$notice")" = 0.1.2 ] || fail "the next notice was lost"
		if [ "$status" = 0 ]; then
			[ "$rc" = 0 ] || fail "exit $rc"
			pending_is ""
		else
			[ "$rc" = 75 ] || fail "exit $rc"
			pending_is "version=0.1.1 tries=1"
		fi
		settled
	done
done

# Two runs at once: the second waits, so neither loses the version of the other.
stubbed together
echo 0.1.1 >"$notice"
echo '[ "$*" != "upgrade 0.1.1" ] || { touch "$FAKE/started"; while [ ! -e "$FAKE/go" ]; do /bin/sleep 0.05; done; }' >"$FAKE/during"
mkdir "$FAKE/bin"
printf '#!/bin/sh\nexec /bin/sleep 0.05\n' >"$FAKE/bin/sleep"
chmod +x "$FAKE/bin/sleep"
run_env bash "$repo/deploy/upgrade.sh" &
runner=$!
until_true test -e "$FAKE/started"
env -i PATH="$FAKE/bin:$work/stub:/usr/bin:/bin" FAKE="$FAKE" bash "$repo/deploy/upgrade.sh" retry >"$FAKE/second" 2>&1 &
second=$!
until_true grep -q "waiting for another run" "$FAKE/second"
echo 0.1.2 >"$notice"
touch "$FAKE/go"
wait "$runner" || fail "first: exit $?: $(cat "$FAKE/out")"
wait "$second" || fail "second: exit $?: $(cat "$FAKE/second")"
calls_are "upgrade 0.1.1,upgrade 0.1.2,"
pending_is ""

# Through the real compose.sh: release 0.1.0 serves as blue on schema 5, and 0.1.1 brings schema 6.
real() {
	begin "$1"
	local dir
	for dir in ids byid image images policy schema-of unhealthy unready crashes; do mkdir "$FAKE/$dir"; done
	touch "$FAKE/images/0.1.0" "$FAKE/running/proxy" "$FAKE/exists/proxy" "$FAKE/running/cardout-blue" \
		"$FAKE/exists/cardout-blue" "$FAKE/policy/cardout-blue"
	echo aaaaaaaaaaab >"$FAKE/ids/cardout-blue"
	echo cardout-blue >"$FAKE/byid/aaaaaaaaaaab"
	echo 0.1.0 >"$FAKE/image/cardout-blue"
	echo 5 >"$FAKE/schema-of/0.1.0"
	echo 6 >"$FAKE/schema-of/0.1.1"
	echo "CARDOUT_READY_WAIT=1" >>"$repo/.env"
	printf '%s\n' "current_image=$repo_name:0.1.0" current_schema=5 previous_image= previous_schema= >"$state/rollback"
}
# serves passes when the one color that runs is ready, on release $1.
serves() {
	local color
	color=$(ls "$FAKE/running" | grep '^cardout-' || true)
	[ "$(wc -l <<<"$color" | tr -d ' ')" = 1 ] && ready "$color" && [ "$(cat "$FAKE/image/$color")" = "$1" ] ||
		fail "$1 does not serve, but: $color: $(cat "$FAKE/out")"
	grep -qxF "CARDOUT_IMAGE=$repo_name:$1" "$repo/.env.image" || fail ".env.image: $(cat "$repo/.env.image")"
	[ ! -e "$state/switch" ] || fail "the journal stayed"
}

real real-upgrade
echo 0.1.1 >"$notice"
upgrades 0
serves 0.1.1
[ "$(cat "$FAKE/info" 2>/dev/null)" = "{\"text\":\"CardOut upgraded 0.1.0 -> 0.1.1 on $(uname -n | tr -cd 'A-Za-z0-9._-')\"}" ] ||
	fail "no news of the upgrade: $(cat "$FAKE/info" 2>/dev/null)"
alerts_are 0
echo 0.1.1 >"$notice"
upgrades 0
[ "$(grep -c "docker pull" "$FAKE/log")" = 1 ] || fail "upgraded twice"

for refused in "0.1.0|not newer" "0.2.0|without an operator" "0.1.1|is held"; do
	real "real-refused-${refused%%|*}"
	echo 0.1.1 >"$state/held"
	echo "${refused%%|*}" >"$notice"
	upgrades 0
	says "${refused#*|}"
	serves 0.1.0
	logged "docker pull" && fail "pulled"
	pending_is ""
	alerts_are 0
done

real real-bad-release
touch "$FAKE/unready/0.1.1"
echo 0.1.1 >"$notice"
upgrades 79
serves 0.1.0
alerts_are 1 "version 0\.1\.1 did not become ready"
grep -qx 0.1.1 "$state/held" || fail "not held"
upgrades 0
alerts_are 1 ""

real real-pull-fails
touch "$FAKE/pull-fail"
echo 0.1.1 >"$notice"
upgrades 75
serves 0.1.0
rm "$FAKE/pull-fail"
upgrades 0
serves 0.1.1

real real-locked
hold() {
	perl -MFcntl=:flock -e 'open(my $d, "<&=", 0) or die; flock($d, LOCK_EX) or die; open(my $f, ">", $ARGV[0]); close $f; exec "/bin/sleep", "60"' \
		"$FAKE/locked" <"$repo" &
	holder=$!
	until_true test -e "$FAKE/locked"
}
# what a program opens is closed on exec, but the descriptor 0 it was given is not
hold
echo 0.1.1 >"$notice"
upgrades 75
pending_is "version=0.1.1 tries=0"
[ ! -e "$notice" ] || fail "the path unit would spin"
kill "$holder"
wait "$holder" 2>/dev/null || true
upgrades 0
serves 0.1.1

# Killed with the old version stopped and the host rebooted: the recovery unit brings a version back,
# and the pending one is then installed.
real real-killed
echo 0.1.1 >"$notice"
echo "stop -t 20 cardout-blue" >"$FAKE/kill-after"
upgrades 75
[ -e "$state/switch" ] || fail "not killed part-way"
rm -f "$FAKE/running/cardout-green" # it has no restart policy yet
ready cardout-blue && fail "the old version serves, so there is nothing to recover"
upgrades 0 recover
serves 0.1.0
upgrades 0
serves 0.1.1

# The units name each other, the script and the statuses it ends in.
case_name=units
has() { grep -qxF "$2" "$src/systemd/$1" || fail "$1 has no $2"; }
has cardout-upgrade.path "PathExists=/opt/cardout/cardout-data/notice/version"
has cardout-upgrade.service "ExecStart=/bin/bash deploy/upgrade.sh"
has cardout-upgrade.service "SuccessExitStatus=75"
for unit in cardout-upgrade.service cardout-upgrade-alert.service; do
	has "$unit" "RuntimeDirectory=cardout-upgrade"
	has "$unit" "RuntimeDirectoryPreserve=yes"
done
grep -q "^ExecStopPost=.*sleep 30" "$src/systemd/cardout-upgrade.service" || fail "nothing slows down a job that fails at once"
has cardout-upgrade.service "WorkingDirectory=-/opt/cardout"
has cardout-recover.service "ExecStart=/bin/bash deploy/upgrade.sh recover"
has cardout-recover.service "Before=cardout-upgrade.service"
# the backup a boot catches up on waits for the switch to be finished or undone
grep -qE "^After=(.* )?cardout-recover\.service( |$)" "$src/systemd/cardout-backup.service" || fail "the backup may start before recovery"
has cardout-upgrade-alert.service "ExecStart=/bin/bash deploy/upgrade.sh alert"
has cardout-recover.service "ExecStopPost=/bin/bash deploy/upgrade.sh alert"
has cardout-upgrade.service "OnFailure=cardout-upgrade-alert.service"
[ "$(cat "$src"/systemd/* | grep -c "^OnFailure=cardout-upgrade-alert")" = 1 ] || fail "with two units to alert for, systemd gives no status"
for unit in cardout-upgrade.service cardout-recover.service; do
	has "$unit" "KillMode=mixed"
done
grep -qE "^(Requires|BindsTo|Requisite)=" "$src"/systemd/cardout-{upgrade,recover,upgrade-alert}.service && fail "a unit is not run without another"
[ -x "$src/upgrade.sh" ] || fail "deploy/upgrade.sh is not executable"

if [ "$failures" -ne 0 ]; then
	echo "upgrade_test: $failures failure(s)" >&2
	exit 1
fi
echo "upgrade_test: ok"

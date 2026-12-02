#!/bin/bash
# Coverage gate: every Go package with tests, the Go total and the web JS lines must reach
# COVER_MIN percent (default 85). Writes the Go profile to COVER_PROFILE (default coverage.out).
set -euo pipefail

min=${COVER_MIN:-85}
profile=${COVER_PROFILE:-coverage.out}
cd "$(dirname "$0")/.."

out=$(mktemp)
trap 'rm -f "$out"' EXIT

go test -race -cover -coverprofile="$profile" ./... | tee "$out"

status=0
low=$(awk -v min="$min" '
	/^ok / && /coverage: [0-9.]+% of statements/ {
		for (i = 1; i <= NF; i++) if ($i == "coverage:") pct = $(i + 1)
		sub("%", "", pct)
		if (pct + 0 < min + 0) printf "  %s %s%%\n", $2, pct
	}' "$out")
if [ -n "$low" ]; then
	echo "coverage: Go packages below ${min}%:" >&2
	echo "$low" >&2
	status=1
fi

total=$(go tool cover -func="$profile" | awk '/^total:/ { sub("%", "", $NF); print $NF }')
echo "coverage: Go total ${total}%"
if awk -v t="$total" -v min="$min" 'BEGIN { exit !(t + 0 < min + 0) }'; then
	echo "coverage: Go total ${total}% is below ${min}%" >&2
	status=1
fi

if ! node --test --experimental-test-coverage --test-coverage-lines="$min" web/static/js/; then
	echo "coverage: web JS tests failed or line coverage is below ${min}%" >&2
	status=1
fi

exit "$status"

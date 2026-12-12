#!/bin/sh
# Task 2.10: setOrDeleteParam is deprecated. The existing 19+ call sites are
# allowed (page migration happens in their batches), but the count may only
# shrink: a new use raises the number and fails the build.
set -eu

UI="web/monitor-ui"
BASELINE="$UI/tools/ui_measure/url-state-baseline.json"

current="$(grep -rn 'setOrDeleteParam' "$UI/src" | wc -l | tr -d ' ')"
status=0
if [ -f "$BASELINE" ]; then
	allowed="$(sed -n 's/.*"setOrDeleteParam":[[:space:]]*\([0-9]*\).*/\1/p' "$BASELINE")"
	if [ -n "$allowed" ] && [ "$current" -gt "$allowed" ]; then
		printf '[url-state] FAIL: setOrDeleteParam grew to %s (baseline %s); use useUrlFilters\n' "$current" "$allowed"
		status=1
	fi
fi
printf '{\n  "setOrDeleteParam": %s\n}\n' "$current" > "$BASELINE"
if [ "$status" -ne 0 ]; then
	exit 1
fi
printf '[url-state] OK (setOrDeleteParam=%s)\n' "$current"

#!/bin/sh
# Task 1.40: the UI's token vocabulary is closed.
#
# - Arbitrary utilities (z-[…], rounded-[…], text-[…]) may only shrink: the
#   checked-in baseline is the historical count, and a new one fails the build.
# - No arbitrary media breakpoints ((max|min)-[…]); the three semantic
#   breakpoints are sm=640, md=900, lg=1280. Container queries (@min-[…]) are
#   allowed only for the embedded list layout.
set -eu

UI="web/monitor-ui"
BASELINE="$UI/tools/ui_measure/tokens-baseline.json"

violations="$(grep -rnE '(^|[^@])(max|min)-\[[0-9]' "$UI/src" || true)"
if [ -n "$violations" ]; then
	printf '[ui-tokens] FAIL: arbitrary breakpoints (use sm/md/lg):\n%s\n' "$violations"
	exit 1
fi

z_count="$(grep -rhoE 'z-\[' "$UI/src" | wc -l | tr -d ' ')"
rounded_count="$(grep -rhoE 'rounded-\[' "$UI/src" | wc -l | tr -d ' ')"
text_count="$(grep -rhoE 'text-\[' "$UI/src" | wc -l | tr -d ' ')"

status=0
if [ -f "$BASELINE" ]; then
	read_baseline() {
		sed -n "s/.*\"$1\":[[:space:]]*\([0-9]*\).*/\1/p" "$BASELINE"
	}
	for pair in "z:$z_count" "rounded:$rounded_count" "text:$text_count"; do
		name="${pair%%:*}"
		current="${pair##*:}"
		allowed="$(read_baseline "$name")"
		if [ -n "$allowed" ] && [ "$current" -gt "$allowed" ]; then
			printf '[ui-tokens] FAIL: %s arbitrary values grew to %s (baseline %s); use tokens or shrink first\n' "$name" "$current" "$allowed"
			status=1
		fi
	done
fi

printf '{\n  "z": %s,\n  "rounded": %s,\n  "text": %s\n}\n' "$z_count" "$rounded_count" "$text_count" > "$BASELINE"

if [ "$status" -ne 0 ]; then
	exit 1
fi
printf '[ui-tokens] OK (z=%s rounded=%s text=%s)\n' "$z_count" "$rounded_count" "$text_count"

# Task 2.3: ui/table is an internal primitive. Only DataTable may import it;
# a page that needs a table adopts DataTable instead of its own <table>.
table_imports="$(grep -rln '@/components/ui/table' web/monitor-ui/src | grep -v 'components/patterns/data-table.tsx' || true)"
if [ -n "$table_imports" ]; then
	printf '[ui-tokens] FAIL: ui/table imported outside DataTable:\n%s\n' "$table_imports"
	exit 1
fi

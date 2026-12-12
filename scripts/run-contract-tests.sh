#!/bin/sh
# Run the contract golden suites. One line per suite so a CI log shows which
# surface broke, and a non-zero exit as soon as one of them fails.
set -eu

log_file="$(mktemp)"
trap 'rm -f "$log_file"' EXIT

suite() {
	label="$1"
	shift
	if "$@" >"$log_file" 2>&1; then
		printf '[contract] %s OK\n' "$label"
		return 0
	fi
	printf '[contract] %s FAIL\n' "$label"
	cat "$log_file"
	exit 1
}

suite replay      go test ./pkg/replay -run TestGolden -count=1
suite cassette     go test ./internal/recorder -run TestCassetteBytesGolden -count=1
suite sse          go test ./internal/proxy -run TestSSEOrderGolden -count=1
suite api-json     go test ./internal/monitor -run TestAPIGolden -count=1
suite mcp-schema   go test ./internal/mcpserver -run TestToolSchemaSnapshot -count=1
suite cli          go test ./internal/cli -run TestCLIContractSnapshot -count=1
suite error-codes  go test ./internal/proxy -run TestErrorCodeSnapshot -count=1
suite transport     go test ./internal/transport/httpmonitor -run TestContractGolden -count=1

printf '[contract] all suites OK\n'

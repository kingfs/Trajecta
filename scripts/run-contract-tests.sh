#!/bin/sh
# Run the contract golden suites. One line per suite so a CI log shows which
# surface broke, and a non-zero exit as soon as one fails.
#
# These are the surfaces a downstream user or script depends on byte for byte:
# replay reads both cassette layouts, the recorder writes a frozen cassette,
# the proxy forwards a streamed response unchanged, the Monitor read APIs keep
# their JSON shapes, the MCP tool schemas stay callable by name, and the CLI
# keeps its help text, error envelope and exit codes. Add a suite here when a
# new contract golden lands.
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
suite cli-help     go test ./internal/cli -run TestCLIHelpSnapshots -count=1

printf '[contract] all suites OK\n'

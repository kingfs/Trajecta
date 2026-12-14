#!/bin/sh
# 1.10: one outbound HTTP policy.
#
# Probes, discovery, the Monitor's release check and the CLI go through
# internal/platform/httpx, which owns timeouts and retry rules. The data plane
# is the deliberate exception: its SSE transport has no overall timeout and
# never retries. Allowlisted paths below carry that reason.
set -eu

violations="$(grep -rn '&http\.Client{\|http\.DefaultClient' --include='*.go' internal cmd pkg \
	| grep -v '_test\.go:' || true)"

for prefix in \
	internal/platform/httpx/ \
	internal/netproxy/ \
	internal/proxy/ \
	internal/testnet/ \
	internal/responses/tools/mcp/ \
	internal/responses/runtime/tokenize_counter.go
do
	violations="$(printf '%s\n' "$violations" | grep -v "^$prefix" || true)"
done

if [ -n "$violations" ]; then
	printf '[httpclients] FAIL: these clients bypass internal/platform/httpx:\n%s\n' "$violations"
	printf '%s\n' 'Use httpx.NewClient(...).HTTP() for non-streaming calls, or allowlist the path with a reason.'
	exit 1
fi

printf '[httpclients] OK\n'

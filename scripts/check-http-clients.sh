#!/bin/sh
# 1.10: one outbound HTTP policy.
#
# Probes, discovery, the Monitor's release check and the CLI go through
# internal/platform/httpx, which owns timeouts and retry rules. The data plane
# is the deliberate exception: its SSE transport has no overall timeout and
# never retries. Allowlisted paths below carry that reason.
set -eu

violations="$(grep -rn -E 'http\.Client\{|http\.DefaultClient|http\.(Get|Post|Head)\(|new\(http\.Client\)' --include='*.go' internal cmd pkg \
	| grep -v '_test\.go:' || true)"

# Allowlisted paths, each for a concrete reason:
# - internal/platform/httpx/: the shared client itself
# - internal/netproxy/: builds the proxy transport and its own wrapper client
# - internal/proxy/: the SSE data plane, which must keep its own transport
# - internal/testnet/: the test loopback guard
# - internal/responses/tools/mcp/: existing POST path with a request-context timeout
# - internal/responses/runtime/tokenize_counter.go: existing POST path with a request-context timeout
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

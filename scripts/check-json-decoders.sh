#!/bin/sh
# Fail when a JSON decode bypasses internal/platform/httpx.
#
# X-02: an authenticated client could send an unbounded body to a handler that
# used a bare json.NewDecoder, so memory use was attacker-controlled. Handler
# request bodies now go through httpx.DecodeJSON/NewDecoder, which wraps
# http.MaxBytesReader. This scan also sees decoders of things that are not
# request bodies (upstream responses, already-parsed strings, in-process
# buffers); those still need an `httpx-allowlist` comment naming their reason,
# as do decoders whose input was explicitly bounded before the decode. The httpx
# implementation itself is the only path exemption.
set -eu

violations="$(grep -rn 'json\.NewDecoder' --include='*.go' internal cmd pkg \
	| grep -v '_test\.go:' \
	| grep -v 'httpx-allowlist' \
	| grep -v '^internal/platform/httpx/decode\.go:' || true)"

if [ -n "$violations" ]; then
	printf '[decoders] FAIL: these decoders bypass internal/platform/httpx:\n%s\n' "$violations"
	printf '%s\n' 'Use httpx.DecodeJSON (or httpx.NewDecoder when decoder options are needed), or add an httpx-allowlist comment stating why this is not an unbounded request-body decode (the input is already bounded, or it is not an HTTP request body).'
	exit 1
fi

printf '[decoders] OK\n'

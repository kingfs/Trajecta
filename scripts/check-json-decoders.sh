#!/bin/sh
# Fail when a request-body JSON decode bypasses internal/platform/httpx.
#
# X-02: an authenticated client could send an unbounded body to a handler that
# used a bare json.NewDecoder, so memory use was attacker-controlled. Every
# request-body decode now goes through httpx.DecodeJSON/NewDecoder, which wraps
# http.MaxBytesReader. The only exceptions are decoders whose input was already
# bounded before the decode (they carry an `httpx-allowlist` comment) and the
# httpx implementation itself.
set -eu

violations="$(grep -rn 'json\.NewDecoder' --include='*.go' internal cmd pkg \
	| grep -v '_test\.go:' \
	| grep -v 'httpx-allowlist' \
	| grep -v '^internal/platform/httpx/decode\.go:' || true)"

if [ -n "$violations" ]; then
	printf '[decoders] FAIL: these request-body decoders bypass internal/platform/httpx:\n%s\n' "$violations"
	printf '%s\n' 'Use httpx.DecodeJSON (or httpx.NewDecoder when decoder options are needed), or add an httpx-allowlist comment explaining why the input is already bounded.'
	exit 1
fi

printf '[decoders] OK\n'

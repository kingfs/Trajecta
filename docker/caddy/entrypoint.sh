#!/bin/sh
# Prepare the shared certificate directory, then run Caddy.
#
# The Trajecta container writes the imported certificate into this directory and
# asks the admin endpoint to reload. Caddy only reads files, so the very first
# start has to put something valid there: the image's self-signed default. An
# existing pair is never overwritten - it is either a previous import or the
# default from an earlier boot.
#
# The Caddyfile is the opposite: it is a deployment artifact, not operator
# state. It is copied from the image on every start so a container recreated
# from a newer image picks up new sites (for example the LLM proxy listener)
# instead of keeping the previous version's file in the shared volume forever.
# The certificate pair lives beside it and is never touched by this refresh.
set -eu

cert_dir="${TRAJECTA_CERT_DIR:-/certs}"

mkdir -p "$cert_dir"

if [ ! -s "$cert_dir/active.crt" ] || [ ! -s "$cert_dir/active.key" ]; then
	cp /etc/caddy/certs/default.crt "$cert_dir/active.crt"
	cp /etc/caddy/certs/default.key "$cert_dir/active.key"
	chmod 644 "$cert_dir/active.crt"
	chmod 600 "$cert_dir/active.key"
fi

cp /etc/caddy/Caddyfile "$cert_dir/Caddyfile"

exec caddy run --config /etc/caddy/Caddyfile --adapter caddyfile

#!/bin/sh
# Prepare the shared certificate directory, then run Caddy.
#
# The Trajecta container writes the imported certificate into this directory and
# asks the admin endpoint to reload. Caddy only reads files, so the very first
# start has to put something valid there: the image's self-signed default. An
# existing pair is never overwritten - it is either a previous import or the
# default from an earlier boot.
set -eu

cert_dir="${TRAJECTA_CERT_DIR:-/certs}"
sites_dir="$cert_dir/sites"

mkdir -p "$cert_dir" "$sites_dir"

if [ ! -s "$cert_dir/active.crt" ] || [ ! -s "$cert_dir/active.key" ]; then
	cp /etc/caddy/certs/default.crt "$cert_dir/active.crt"
	cp /etc/caddy/certs/default.key "$cert_dir/active.key"
	chmod 644 "$cert_dir/active.crt"
	chmod 600 "$cert_dir/active.key"
fi

# Trajecta posts this exact document back to /load after a certificate change.
# Seeding it here means both containers agree on one configuration without a
# second mount.
if [ ! -s "$cert_dir/Caddyfile" ]; then
	cp /etc/caddy/Caddyfile "$cert_dir/Caddyfile"
fi

# The LLM proxy's HTTPS listener is off unless explicitly enabled. Write an
# empty site file instead of leaving the directory empty: a Caddyfile glob
# import that matches nothing is a configuration error.
if [ "${TRAJECTA_LLM_HTTPS:-off}" = "on" ]; then
	cat >"$sites_dir/llm-https.caddy" <<'SITE'
:8443 {
	tls /certs/active.crt /certs/active.key
	encode zstd gzip
	reverse_proxy {$TRAJECTA_LLM_UPSTREAM:trajecta:8080}
}
SITE
else
	: >"$sites_dir/llm-https.caddy"
fi

exec caddy run --config /etc/caddy/Caddyfile --adapter caddyfile

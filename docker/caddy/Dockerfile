# The TLS front end for the Monitor and the LLM proxy.
#
# A stock Caddy image plus one thing it does not ship: a self-signed certificate
# generated at build time. Committing a private key to the repository would be a
# worse default than generating one per image build, and the operator replaces it
# from the Monitor's certificate page when they have a real one.
#
# The certificate is generated in its own stage so the final image carries no
# openssl and no build tooling.
FROM alpine:3.22 AS certgen

RUN apk add --no-cache openssl

RUN mkdir -p /certs && \
	openssl req -x509 -newkey rsa:2048 -sha256 -days 3650 -nodes \
		-keyout /certs/default.key \
		-out /certs/default.crt \
		-subj "/CN=trajecta.local" \
		-addext "subjectAltName=DNS:trajecta.local,DNS:localhost,DNS:caddy,IP:127.0.0.1" && \
	chmod 600 /certs/default.key

FROM caddy:2.11.9

COPY --from=certgen /certs/ /etc/caddy/certs/
COPY Caddyfile /etc/caddy/Caddyfile
COPY entrypoint.sh /usr/local/bin/trajecta-caddy-entrypoint
RUN chmod 0755 /usr/local/bin/trajecta-caddy-entrypoint

# The shared certificate directory: /certs is a volume so an imported pair
# survives a container recreate. The entrypoint seeds the pair and refreshes the
# Caddyfile from the image on every start.
VOLUME ["/certs"]

EXPOSE 443 8443

HEALTHCHECK --interval=10s --timeout=3s --start-period=5s --retries=6 \
	CMD wget -q --header='Origin: http://127.0.0.1:2019' -O /dev/null http://127.0.0.1:2019/config/ || exit 1

ENTRYPOINT ["/usr/local/bin/trajecta-caddy-entrypoint"]

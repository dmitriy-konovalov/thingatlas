#!/bin/sh
# Wait until the pinned provider serves discovery through the stand's TLS
# boundary. The wait probe skips certificate verification; the application
# itself trusts the run CA through SSL_CERT_FILE.
set -eu

url="${THINGATLAS_ISSUER:-https://keycloak.localhost:9443/realms/thingatlas-identity-test}/.well-known/openid-configuration"
attempt=0
until wget -q -O /dev/null "$url"; do
  attempt=$((attempt + 1))
  if [ "$attempt" -ge 120 ]; then
    echo "provider discovery did not become ready: $url" >&2
    exit 1
  fi
  sleep 2
done

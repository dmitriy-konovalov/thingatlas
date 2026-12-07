#!/usr/bin/env bash
# Create a run-local CA and one server certificate for every stand hostname.
# Services trust the CA through SSL_CERT_FILE; the browser context trusts the
# run through Playwright's ignoreHTTPSErrors setting (documented in README).
set -euo pipefail

source "$(dirname "$0")/env.sh"

CERT_DIR="$DATA_DIR/certs"
mkdir -p "$CERT_DIR"

if [[ -s "$CERT_DIR/root.crt" && -s "$CERT_DIR/site.crt" && -s "$CERT_DIR/site.key" \
  && -s "$CERT_DIR/mailpit.crt" && -s "$CERT_DIR/mailpit.key" ]]; then
  exit 0
fi

umask_before="$(umask)"
umask 077

openssl genrsa -out "$CERT_DIR/root.key" 4096 >/dev/null 2>&1
openssl req -x509 -new -nodes -sha256 -days 3650 \
  -key "$CERT_DIR/root.key" \
  -subj "/CN=ThingAtlas hosted identity stand local CA" \
  -out "$CERT_DIR/root.crt"

openssl genrsa -out "$CERT_DIR/site.key" 2048 >/dev/null 2>&1
openssl req -new -sha256 \
  -key "$CERT_DIR/site.key" \
  -subj "/CN=localhost" \
  -out "$CERT_DIR/site.csr"

cat >"$CERT_DIR/site.ext" <<'EOF'
subjectAltName=DNS:localhost,DNS:client.localhost,DNS:keycloak.localhost,IP:127.0.0.1
extendedKeyUsage=serverAuth
keyUsage=digitalSignature,keyEncipherment
basicConstraints=CA:FALSE
EOF

openssl x509 -req -sha256 -days 825 \
  -in "$CERT_DIR/site.csr" \
  -CA "$CERT_DIR/root.crt" \
  -CAkey "$CERT_DIR/root.key" \
  -CAcreateserial \
  -extfile "$CERT_DIR/site.ext" \
  -out "$CERT_DIR/site.crt"

# Mailpit serves STARTTLS to the application's mandatory SMTP auth path.
openssl genrsa -out "$CERT_DIR/mailpit.key" 2048 >/dev/null 2>&1
openssl req -new -sha256 \
  -key "$CERT_DIR/mailpit.key" \
  -subj "/CN=mailpit" \
  -out "$CERT_DIR/mailpit.csr"

cat >"$CERT_DIR/mailpit.ext" <<'EOF'
subjectAltName=DNS:mailpit
extendedKeyUsage=serverAuth
keyUsage=digitalSignature,keyEncipherment
basicConstraints=CA:FALSE
EOF

openssl x509 -req -sha256 -days 825 \
  -in "$CERT_DIR/mailpit.csr" \
  -CA "$CERT_DIR/root.crt" \
  -CAkey "$CERT_DIR/root.key" \
  -CAcreateserial \
  -extfile "$CERT_DIR/mailpit.ext" \
  -out "$CERT_DIR/mailpit.crt"

rm -f "$CERT_DIR/site.csr" "$CERT_DIR/site.ext" "$CERT_DIR/mailpit.csr" "$CERT_DIR/mailpit.ext" "$CERT_DIR/root.srl"
chmod 600 "$CERT_DIR/root.key" "$CERT_DIR/site.key" "$CERT_DIR/mailpit.key"
umask "$umask_before"

#!/usr/bin/env bash
# Generate the local SMTP CA and Mailpit server certificate used by the stand.
# The CA is trusted only by the application container, so the SMTP relay can
# require STARTTLS without weakening the production mailer configuration.
set -euo pipefail

source "$(dirname "$0")/env.sh"

SMTP_DIR="$STAND_DIR/.data/smtp"

ensure_smtp_certs() {
  mkdir -p "$SMTP_DIR"

  if [[ -s "$SMTP_DIR/ca.crt" && -s "$SMTP_DIR/ca.key" &&
    -s "$SMTP_DIR/server.crt" && -s "$SMTP_DIR/server.key" ]]; then
    return 0
  fi

  local umask_before
  umask_before="$(umask)"
  umask 077

  openssl genrsa -out "$SMTP_DIR/ca.key" 4096 >/dev/null 2>&1
  openssl req -x509 -new -nodes -sha256 -days 3650 \
    -key "$SMTP_DIR/ca.key" \
    -subj "/CN=ThingAtlas hosted-pilot local SMTP CA" \
    -out "$SMTP_DIR/ca.crt"

  openssl genrsa -out "$SMTP_DIR/server.key" 2048 >/dev/null 2>&1
  openssl req -new -sha256 \
    -key "$SMTP_DIR/server.key" \
    -subj "/CN=mailpit" \
    -out "$SMTP_DIR/server.csr"

  cat >"$SMTP_DIR/server.ext" <<'EOF'
subjectAltName=DNS:mailpit
extendedKeyUsage=serverAuth
keyUsage=digitalSignature,keyEncipherment
basicConstraints=CA:FALSE
EOF

  openssl x509 -req -sha256 -days 825 \
    -in "$SMTP_DIR/server.csr" \
    -CA "$SMTP_DIR/ca.crt" \
    -CAkey "$SMTP_DIR/ca.key" \
    -CAcreateserial \
    -extfile "$SMTP_DIR/server.ext" \
    -out "$SMTP_DIR/server.crt"

  rm -f "$SMTP_DIR/server.csr" "$SMTP_DIR/server.ext" "$SMTP_DIR/ca.srl"
  chmod 600 "$SMTP_DIR/ca.key" "$SMTP_DIR/server.key"
  umask "$umask_before"
}

ensure_smtp_certs

# Hosted-pilot acceptance stand

A local stand that runs the hosted configuration from `docs/hosted-pilot.md`
against real infrastructure, so the end-to-end criterion of issue #10 can be
exercised outside Go unit tests.

| Piece | Replacement |
| --- | --- |
| PostgreSQL | `postgres:16-alpine` on `localhost:15433` |
| Revocation journal | A second `postgres:16-alpine` container on `localhost:15434`, with its own volume |
| HTTPS boundary | Caddy with its internal CA on `https://localhost:8543` |
| Mail relay | Mailpit SMTP with STARTTLS on `localhost:1125`, UI and API on `localhost:8125` |
| Application | Production image built from this repository, cloud mode |
| Client | The frontend build embedded in the application image |

One origin serves both the client and the service API, so the operator request
and the browser cross the same TLS boundary.

The application's mailer refuses plaintext authentication to a non-localhost
host. `certs.sh` therefore creates a local CA and a `mailpit` server certificate
under `.data/smtp`; Mailpit requires STARTTLS and the application trusts that CA
through `SSL_CERT_DIR`. Re-running `up.sh` reuses the existing certificates.

## Usage

```bash
stand/hosted-pilot/up.sh
stand/hosted-pilot/run-acceptance.sh
stand/hosted-pilot/down.sh            # add --volumes for a clean database
```

`run-acceptance.sh` runs two Playwright phases around a real application
restart. It writes the collection UUID to `.runtime/collection-id` and uses it
to prove that a repeated preparation after the restart returns the same
collection. The scenario uses `frontend/test/playwright.hosted-pilot.config.ts`;
the regular E2E suite ignores it because it needs this stand.

The owner account is local: `owner@example.test` is only an identifier, and the
invitation is read from Mailpit rather than a real mailbox. The default owner
password in `env.sh` passes the registration form's strength check. For a clean
database and fresh Mailpit messages, run `down.sh --volumes` before `up.sh`.

## Revocation journal

The application stores hosted membership revocations in `revocation-postgres`,
a separate container and `revocation-data` volume from the working database.
The stand keeps `HBOX_CLOUD_REVOCATION_WRITER_GENERATION` under
`.runtime/revocation-generation`. `up.sh` and the restart inside
`run-acceptance.sh` call `next_writer_generation`, which increments the stored
value and recreates the application with it. Generation `1` is used only when
that file is absent and the journal is fresh.

Use the helper for any manual restart:

```bash
source stand/hosted-pilot/env.sh
source stand/hosted-pilot/app.sh
next_writer_generation
compose up -d --wait --wait-timeout 240 app
```

Do not use `docker compose restart app`: it keeps the old environment, and the
journal fences the old generation at startup. `down.sh` keeps the generation
file when volumes survive so the next `up.sh` can increment it. `down.sh
--volumes` removes the journal volume and resets the counter along with it. If
`.runtime` is lost while the journal volume survives, set
`HBOX_CLOUD_REVOCATION_WRITER_GENERATION` above the value recorded in
`membership_revocation_writer` before `up.sh`; the application refuses to start
with a fenced generation.

Inspect the journal without touching working data:

```bash
docker compose -f stand/hosted-pilot/docker-compose.yml \
  exec revocation-postgres psql -U revocation -d revocation \
  -c 'SELECT singleton, generation FROM membership_revocation_writer;'
```

The stand's journal container is local and unencrypted like the working
PostgreSQL, but the data, volume and process are independent. In a pilot
deployment give the journal its own credentials, backups and failure domain,
and never restore an older journal over newer working storage. See the restart
and restore rules in `docs/hosted-pilot.md`.

## Image

The compose file expects `thingatlas-local:e54ea2a4`, built from this commit:

```bash
docker build \
  --build-arg COMMIT="$(git rev-parse HEAD)" \
  --build-arg VERSION=local \
  -t thingatlas-local:e54ea2a4 .
```

The stand sets `HBOX_CLOUD_CORRESPONDING_SOURCE_URL` to a placeholder address
so the source offer can be checked in the browser. The placeholder is not a
real public source location; the release workflow publishes the real archive.
Because cloud mode requires the running build's commit, an image built without
`--build-arg COMMIT` is rejected at startup. Rebuild with the command above when
that happens.

If the image is absent, `docker compose up` builds it from the Dockerfile.

## What the scenario checks

1. The operator prepares a collection twice over HTTPS and receives one UUID.
2. The invitation arrives through SMTP, and its link carries the one-time token
   in the URL fragment.
3. The owner registers in the browser and confirms the invitation implicitly.
4. Ordinary access is denied while the activity is unconfirmed.
5. The first activity revision enables inventory access.
6. A revision whose response is lost still commits; the UI reflects the
   inactive state before the operator retries.
7. The exact retry is safe, a stale revision changes nothing, and reactivation
   restores access.
8. After a process restart with a higher revocation-journal generation the same
   preparation returns the same UUID and the confirmed active state still
   allows access.

## Reset

`down.sh --volumes` removes the PostgreSQL, revocation-journal, application and
Caddy volumes, and resets the stored writer generation so the next start may use
generation `1` again. Without `--volumes` the journal survives and the next
start receives a higher generation.

## Limitations

This is a local approximation, not the pilot environment: Caddy's internal CA,
a local SMTP CA and Mailpit with accept-any credentials instead of an
authenticated relay, plaintext PostgreSQL on loopback. The journal uses a
separate container and volume but still shares the host, unlike a pilot
deployment's independent failure domain. The browser scenario runs in Chromium
only.

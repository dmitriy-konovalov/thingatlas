# Hosted-pilot acceptance stand

A local stand that runs the hosted configuration from `docs/hosted-pilot.md`
against real infrastructure, so the end-to-end criterion of issue #10 can be
exercised outside Go unit tests.

| Piece | Replacement |
| --- | --- |
| PostgreSQL | `postgres:16-alpine` on `localhost:15433` |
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
8. After a process restart the same preparation returns the same UUID and the
   confirmed active state still allows access.

## Reset

`down.sh --volumes` removes the PostgreSQL, application and Caddy volumes.

## Limitations

This is a local approximation, not the pilot environment: Caddy's internal CA,
a local SMTP CA and Mailpit with accept-any credentials instead of an
authenticated relay, plaintext PostgreSQL on loopback. The browser scenario runs
in Chromium only.

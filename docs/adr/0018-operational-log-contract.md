# 0018: Operational log contract for the core API

- Status: Accepted
- Date: 2026-12-14
- Issue: [#138](https://github.com/dmitriy-konovalov/thingatlas/issues/138), follow-up [#140](https://github.com/dmitriy-konovalov/thingatlas/issues/140)

## Context

The core already emitted JSON on request, but the HTTP line and handler errors
used different request ID fields (`rid` and `req_id`), there was no way to join
a client request with a hosted operation, and the request path was logged
verbatim. Several hosted flows also logged external identity values, OIDC
state and nonce values, and raw dependency errors.

An operator needs one correlation ID per request, a safe route label instead of
the raw path, and stable result codes for the flows that most often fail:
local login, attachment authorization, hosted OIDC, addressed invitations,
personal-data consent and commercial snapshot delivery.

## Decision

1. Every request receives a server-generated ID, returned as `X-Request-ID`.
   The ordinary client cannot choose it.
2. A trusted service-to-service call may adopt the caller's `X-Request-ID`, but
   only after the service credential has been verified. The value must be
   exactly one header value of 1–64 ASCII letters, digits, dots, dashes or
   underscores. Anything else is replaced. Proxy headers alone grant no trust.
3. The core forwards the current ID only to the cabinet service hop. It never
   sends it to the OIDC provider, notifiers or other external addresses.
4. The single final HTTP line is `event=http.request` with `method`, the chi
   route template, `status`, `duration_ms` and `request_id`. An unmatched route
   uses the fixed label `unmatched`; the raw path is not logged.
5. Handler failures are `event=http.error` with `status`, a stable `code` and
   the same `request_id`. A panic is `event=http.panic` with the panic type only
   and a JSON 500 response, and it never prints a separate goroutine dump.
6. JSON mode keeps one object per line on stderr and adds `service=core`.
   `HBOX_LOG_FORMAT=text`, `HBOX_LOG_LEVEL` and the stderr destination stay the
   defaults.
7. Diagnostic events use stable `event` and `code` values. They do not include
   query strings, raw headers, payloads, tokens, passwords, cookies, OIDC code,
   state or nonce values, email addresses, client IPs or external identity IDs.
8. The JSON writer enforces the contract at runtime. Only allowlisted events and
   declared fields with validated shapes reach the line. A missing event falls
   back to `app.log`, an unknown event to `log.unexpected`, and unknown fields,
   `message`, raw `error`/`stack`, caller paths and arbitrary `Interface` or
   `Msgf` values are dropped. A malformed or non-JSON line becomes one fixed
   `log.unexpected` record, so every line is one JSON object with `time`,
   `level`, `service`, `event` and contract fields. Human-readable `message`
   remains a text-mode convenience only.
9. Raw dependency errors are replaced with `error_type` (`oplog.ErrorType`), a
   bounded error class without the error text. Legacy `ErrorStackMarshaler` is
   not installed. `Msgf` and dynamic message concatenation are removed from
   production logging paths.
10. Internal domain IDs stay visible for correlation: `request_id`,
    `operation_id`, collection/group/entity/attachment/thumbnail and template
    IDs, export/import/backup IDs, `notifier_id` and `instance_id`. No secret,
    token, cookie, header, request body, query string, URL, filesystem or blob
    path, file or display name, email address, IP address, external `iss`/`sub`
    or arbitrary user content has an allowed field.
11. Production stdlib and unstructured logs are removed: goose uses a safe
    logger adapter, `http.Server.ErrorLog` emits a fixed structured event,
    startup failures log through the safe logger and exit without a panic,
    `Config.Print` emits a safe configuration event, and currencies,
    background jobs and labelmaker use zerolog events. The reset-password CLI
    prints only its command result and never includes the address in an error.
12. OpenTelemetry is aligned conservatively until an SDK-level sanitizer
    exists: span error recording and status messages are removed, raw
    attributes such as `http.path`, `user.id`, `tenant.id`, `session.id` and
    `oidc.issuer` plus user-content attributes are removed, database query
    capture is disabled, the frontend telemetry proxy drops attributes, events,
    status text and span names, and raw span/log export is disabled (metrics
    remain).

## Consequences

Operators filter on `event`, `code` and `request_id` rather than on messages,
and can join a commercial snapshot delivery or a consent check with the
cabinet's side by the same ID. Message text is no longer a contract, is absent
from JSON records, and may change. The field renaming (`rid`/`req_id` to
`request_id`) breaks any existing filter that used the old names; the operator
documentation names the replacement fields. The writer's field and event
allowlist mirrors the `@thingatlas/logging` record contract used by the
cabinet, billing, landing and logs gateway, so unknown fields cannot cross the
core boundary either.

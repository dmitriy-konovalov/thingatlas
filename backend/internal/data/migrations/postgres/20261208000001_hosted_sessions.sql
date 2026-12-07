-- +goose Up
-- Hosted sessions bind the application token pair to the provider's identity
-- key and browser session identifier. Provider credentials stay server-side.
CREATE TABLE IF NOT EXISTS hosted_sessions
(
    id                uuid PRIMARY KEY,
    created_at        timestamptz NOT NULL,
    updated_at        timestamptz NOT NULL,
    user_id           uuid        NOT NULL
        CONSTRAINT hosted_sessions_users_hosted_sessions
            REFERENCES users
            ON DELETE CASCADE,
    issuer            text        NOT NULL,
    subject           text        NOT NULL,
    sid               text        NOT NULL,
    access_token      text        NOT NULL,
    id_token          text        NOT NULL,
    refresh_token     text        NOT NULL,
    access_expires_at timestamptz NOT NULL,
    lease_until       timestamptz NOT NULL,
    lease_checked_at  timestamptz NOT NULL,
    revoked_at        timestamptz,
    revoked_reason    text
);

CREATE INDEX IF NOT EXISTS hostedsession_issuer_subject ON hosted_sessions (issuer, subject);
CREATE INDEX IF NOT EXISTS hostedsession_issuer_sid ON hosted_sessions (issuer, sid);
CREATE INDEX IF NOT EXISTS hostedsession_revoked_at ON hosted_sessions (revoked_at);

-- Both the user token and its attachment token point at the same session so
-- one revocation ends every derived credential.
ALTER TABLE auth_tokens ADD COLUMN session_id uuid;

CREATE INDEX IF NOT EXISTS authtokens_session_id ON auth_tokens (session_id);

-- A validated back-channel logout token is remembered by (issuer, jti) so a
-- duplicate delivery has no further effect.
CREATE TABLE IF NOT EXISTS hosted_logout_receipts
(
    id         uuid PRIMARY KEY,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    issuer     text        NOT NULL,
    jti        text        NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS hostedlogoutreceipt_issuer_jti
    ON hosted_logout_receipts (issuer, jti);

-- Exports started by a hosted session are checked against that session before
-- the worker commits or publishes the result.
ALTER TABLE exports ADD COLUMN session_id uuid;

CREATE INDEX IF NOT EXISTS export_session_id ON exports (session_id);

-- +goose Down
DROP INDEX IF EXISTS export_session_id;
ALTER TABLE exports DROP COLUMN session_id;
DROP INDEX IF EXISTS hostedlogoutreceipt_issuer_jti;
DROP TABLE IF EXISTS hosted_logout_receipts;
DROP INDEX IF EXISTS authtokens_session_id;
ALTER TABLE auth_tokens DROP COLUMN session_id;
DROP INDEX IF EXISTS hostedsession_revoked_at;
DROP INDEX IF EXISTS hostedsession_issuer_sid;
DROP INDEX IF EXISTS hostedsession_issuer_subject;
DROP TABLE IF EXISTS hosted_sessions;

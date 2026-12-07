-- +goose Up
-- Addressed invitations bind one offer to a hosted identity key or to a
-- verified email. Older and self-hosted invitations keep both recipient
-- fields empty and retain their previous behavior.
ALTER TABLE group_invitation_tokens
    ADD COLUMN recipient_issuer varchar(512),
    ADD COLUMN recipient_subject varchar(255),
    ADD COLUMN recipient_email varchar(320),
    ADD COLUMN role varchar(32) NOT NULL DEFAULT 'user',
    ADD COLUMN revoked_at timestamptz;

-- A continuation is the opaque handle the cabinet receives during
-- registration. Only its hash is stored here; the browser holds the raw value
-- in a short-lived HttpOnly cookie.
CREATE TABLE IF NOT EXISTS hosted_invitation_continuations
(
    id            uuid PRIMARY KEY,
    created_at    timestamptz NOT NULL,
    updated_at    timestamptz NOT NULL,
    handle        bytea       NOT NULL,
    expires_at    timestamptz NOT NULL,
    used_at       timestamptz,
    invitation_id uuid        NOT NULL
        CONSTRAINT hosted_invitation_continuations_group_invitation_tokens_invitation
            REFERENCES group_invitation_tokens
            ON DELETE CASCADE
);

CREATE UNIQUE INDEX IF NOT EXISTS hostedinvitationcontinuation_handle
    ON hosted_invitation_continuations (handle);
CREATE INDEX IF NOT EXISTS hostedinvitationcontinuation_invitation_id
    ON hosted_invitation_continuations (invitation_id);

-- A binding records the fresh OIDC claims captured for one invitation on one
-- hosted session. Email-addressed acceptance reads this record instead of the
-- profile's mutable email, and the record is consumed once.
CREATE TABLE IF NOT EXISTS hosted_invitation_bindings
(
    id             uuid PRIMARY KEY,
    created_at     timestamptz NOT NULL,
    updated_at     timestamptz NOT NULL,
    email          varchar(320) NOT NULL,
    email_verified boolean      NOT NULL DEFAULT false,
    expires_at     timestamptz  NOT NULL,
    consumed_at    timestamptz,
    session_id     uuid         NOT NULL
        CONSTRAINT hosted_invitation_bindings_hosted_sessions_session
            REFERENCES hosted_sessions
            ON DELETE CASCADE,
    invitation_id  uuid         NOT NULL
        CONSTRAINT hosted_invitation_bindings_group_invitation_tokens_invitation
            REFERENCES group_invitation_tokens
            ON DELETE CASCADE
);

CREATE UNIQUE INDEX IF NOT EXISTS hostedinvitationbinding_session_id
    ON hosted_invitation_bindings (session_id);
CREATE INDEX IF NOT EXISTS hostedinvitationbinding_invitation_id
    ON hosted_invitation_bindings (invitation_id);

-- +goose Down
DROP INDEX IF EXISTS hostedinvitationbinding_invitation_id;
DROP INDEX IF EXISTS hostedinvitationbinding_session_id;
DROP TABLE IF EXISTS hosted_invitation_bindings;
DROP INDEX IF EXISTS hostedinvitationcontinuation_invitation_id;
DROP INDEX IF EXISTS hostedinvitationcontinuation_handle;
DROP TABLE IF EXISTS hosted_invitation_continuations;
ALTER TABLE group_invitation_tokens
    DROP COLUMN revoked_at,
    DROP COLUMN role,
    DROP COLUMN recipient_email,
    DROP COLUMN recipient_subject,
    DROP COLUMN recipient_issuer;

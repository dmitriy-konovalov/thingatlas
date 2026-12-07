-- +goose Up
CREATE TABLE commercial_snapshots
(
    id                     uuid        NOT NULL PRIMARY KEY,
    created_at             timestamptz NOT NULL,
    updated_at             timestamptz NOT NULL,
    instance_id            varchar     NOT NULL,
    issuer                 varchar     NOT NULL,
    subject                varchar     NOT NULL,
    version                bigint      NOT NULL,
    revision               bigint      NOT NULL,
    issued_at              timestamptz NOT NULL,
    expires_at             timestamptz NOT NULL,
    received_at            timestamptz NOT NULL,
    canonical_content      text        NOT NULL,
    owned_status           varchar     NOT NULL,
    personal_status        varchar     NOT NULL,
    personal_features      json,
    collection_slots       bigint      NOT NULL,
    items_limit            bigint      NOT NULL,
    attachment_bytes_limit bigint      NOT NULL
);

CREATE UNIQUE INDEX commercialsnapshot_instance_id_issuer_subject
    ON commercial_snapshots (instance_id, issuer, subject);

CREATE INDEX commercialsnapshot_issuer_subject
    ON commercial_snapshots (issuer, subject);

-- Hosted collections are marked explicitly. Self-hosted collections keep the
-- default and continue to create autonomously without commercial snapshots.
ALTER TABLE groups ADD COLUMN hosted boolean NOT NULL DEFAULT false;

-- Remove the pilot's commercial implementation. There are no hosted rows that
-- depend on it, and self-hosted rows keep their data.
DROP INDEX IF EXISTS groups_provision_operation_key;
DROP INDEX IF EXISTS groups_owner_invitation_hash_key;
ALTER TABLE groups
    DROP COLUMN provision_operation,
    DROP COLUMN provision_fingerprint,
    DROP COLUMN owner_invitation_email,
    DROP COLUMN owner_invitation_token,
    DROP COLUMN owner_invitation_hash,
    DROP COLUMN owner_invitation_expires_at,
    DROP COLUMN owner_confirmed_at,
    DROP COLUMN subscription_revision,
    DROP COLUMN subscription_active;

-- +goose Down
DROP TABLE commercial_snapshots;
ALTER TABLE groups DROP COLUMN hosted;
ALTER TABLE groups
    ADD COLUMN provision_operation varchar,
    ADD COLUMN provision_fingerprint varchar,
    ADD COLUMN owner_invitation_email varchar,
    ADD COLUMN owner_invitation_token varchar,
    ADD COLUMN owner_invitation_hash varchar,
    ADD COLUMN owner_invitation_expires_at timestamptz,
    ADD COLUMN owner_confirmed_at timestamptz,
    ADD COLUMN subscription_revision bigint NOT NULL DEFAULT 0,
    ADD COLUMN subscription_active boolean NOT NULL DEFAULT false;
CREATE UNIQUE INDEX groups_provision_operation_key ON groups (provision_operation);
CREATE UNIQUE INDEX groups_owner_invitation_hash_key ON groups (owner_invitation_hash);

-- +goose Up
CREATE TABLE commercial_snapshots
(
    id                     uuid     NOT NULL PRIMARY KEY,
    created_at             datetime NOT NULL,
    updated_at             datetime NOT NULL,
    instance_id            text     NOT NULL,
    issuer                 text     NOT NULL,
    subject                text     NOT NULL,
    version                integer  NOT NULL,
    revision               integer  NOT NULL,
    issued_at              datetime NOT NULL,
    expires_at             datetime NOT NULL,
    received_at            datetime NOT NULL,
    canonical_content      text     NOT NULL,
    owned_status           text     NOT NULL,
    personal_status        text     NOT NULL,
    personal_features      json,
    collection_slots       integer  NOT NULL,
    items_limit            integer  NOT NULL,
    attachment_bytes_limit integer  NOT NULL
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
ALTER TABLE groups DROP COLUMN provision_operation;
ALTER TABLE groups DROP COLUMN provision_fingerprint;
ALTER TABLE groups DROP COLUMN owner_invitation_email;
ALTER TABLE groups DROP COLUMN owner_invitation_token;
ALTER TABLE groups DROP COLUMN owner_invitation_hash;
ALTER TABLE groups DROP COLUMN owner_invitation_expires_at;
ALTER TABLE groups DROP COLUMN owner_confirmed_at;
ALTER TABLE groups DROP COLUMN subscription_revision;
ALTER TABLE groups DROP COLUMN subscription_active;

-- +goose Down
DROP TABLE commercial_snapshots;
ALTER TABLE groups DROP COLUMN hosted;
ALTER TABLE groups ADD COLUMN provision_operation text;
ALTER TABLE groups ADD COLUMN provision_fingerprint text;
ALTER TABLE groups ADD COLUMN owner_invitation_email text;
ALTER TABLE groups ADD COLUMN owner_invitation_token text;
ALTER TABLE groups ADD COLUMN owner_invitation_hash text;
ALTER TABLE groups ADD COLUMN owner_invitation_expires_at datetime;
ALTER TABLE groups ADD COLUMN owner_confirmed_at datetime;
ALTER TABLE groups ADD COLUMN subscription_revision integer NOT NULL DEFAULT 0;
ALTER TABLE groups ADD COLUMN subscription_active boolean NOT NULL DEFAULT false;
CREATE UNIQUE INDEX groups_provision_operation_key ON groups (provision_operation);
CREATE UNIQUE INDEX groups_owner_invitation_hash_key ON groups (owner_invitation_hash);

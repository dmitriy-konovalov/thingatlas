-- +goose Up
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

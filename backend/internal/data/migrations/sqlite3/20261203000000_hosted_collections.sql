-- +goose Up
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

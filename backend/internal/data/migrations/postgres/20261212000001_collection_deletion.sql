-- +goose Up
-- A confirmed final ban closes every collection path immediately. The
-- independent lifecycle journal is its durable authority; this column lets the
-- working copy enforce the ban between journal replay and cleanup.
ALTER TABLE groups ADD COLUMN deletion_confirmed_at timestamptz;

-- The deletion row keeps the operator-visible cleanup result after the
-- collection and its data are gone. The operation UUID resolves an exact retry.
CREATE TABLE IF NOT EXISTS collection_deletions (
    id uuid PRIMARY KEY,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    operation_id uuid NOT NULL UNIQUE,
    collection_id uuid NOT NULL UNIQUE,
    reason varchar(32) NOT NULL,
    requested_at timestamptz NOT NULL,
    confirmed_at timestamptz NOT NULL,
    status varchar(16) NOT NULL DEFAULT 'pending',
    attempts integer NOT NULL DEFAULT 0,
    last_error varchar(1000) NOT NULL DEFAULT '',
    completed_at timestamptz
);

CREATE INDEX IF NOT EXISTS collection_deletions_status
    ON collection_deletions (status);

-- One operator procedure removes a hosted identity's own collections first,
-- then the external identity, and finally the local profile and memberships.
-- The record keeps the identity key and progress for a safe retry and blocks
-- new owned collections while it exists.
CREATE TABLE IF NOT EXISTS account_deletions (
    id uuid PRIMARY KEY,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    operation_id uuid NOT NULL UNIQUE,
    issuer varchar(512) NOT NULL,
    subject varchar(255) NOT NULL,
    requested_at timestamptz NOT NULL,
    status varchar(24) NOT NULL DEFAULT 'collections_pending',
    identity_deleted_at timestamptz,
    local_deleted_at timestamptz,
    attempts integer NOT NULL DEFAULT 0,
    last_error varchar(1000) NOT NULL DEFAULT ''
);

CREATE UNIQUE INDEX IF NOT EXISTS account_deletions_identity
    ON account_deletions (issuer, subject);

-- +goose Down
DROP INDEX IF EXISTS account_deletions_identity;
DROP TABLE IF EXISTS account_deletions;
DROP INDEX IF EXISTS collection_deletions_status;
DROP TABLE IF EXISTS collection_deletions;
ALTER TABLE groups DROP COLUMN deletion_confirmed_at;

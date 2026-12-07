-- +goose Up
-- Operator preparation reserves a collection place for a known hosted identity
-- before its owner has signed in. The prepared collection instead of an owner
-- membership is what counts against the owner's allowance until the owner
-- confirms the one-time preparation invitation.
ALTER TABLE groups
    ADD COLUMN provisioning_operation_id uuid,
    ADD COLUMN provisioning_issuer varchar(512) NOT NULL DEFAULT '',
    ADD COLUMN provisioning_subject varchar(255) NOT NULL DEFAULT '',
    ADD COLUMN provisioning_prepared_at timestamptz,
    ADD COLUMN preparation_confirmed_at timestamptz;

CREATE UNIQUE INDEX IF NOT EXISTS group_provisioning_operation_id
    ON groups (provisioning_operation_id);

-- The one-time owner preparation link is a distinct purpose so it can never be
-- accepted as an ordinary member invitation.
ALTER TABLE group_invitation_tokens
    ADD COLUMN purpose varchar(32) NOT NULL DEFAULT 'member';

-- +goose Down
ALTER TABLE group_invitation_tokens DROP COLUMN purpose;
DROP INDEX IF EXISTS group_provisioning_operation_id;
ALTER TABLE groups
    DROP COLUMN preparation_confirmed_at,
    DROP COLUMN provisioning_prepared_at,
    DROP COLUMN provisioning_subject,
    DROP COLUMN provisioning_issuer,
    DROP COLUMN provisioning_operation_id;

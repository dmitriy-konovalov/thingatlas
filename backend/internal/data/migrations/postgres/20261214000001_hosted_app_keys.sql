-- +goose Up
-- Hosted App keys are standalone API credentials bound to one exact hosted
-- identity and local profile. Only the keyed hash of the secret is stored;
-- the raw bearer token is shown once at creation.
CREATE TABLE IF NOT EXISTS app_keys
(
    id             uuid PRIMARY KEY,
    created_at     timestamptz NOT NULL,
    updated_at     timestamptz NOT NULL,
    issuer         text        NOT NULL,
    subject        text        NOT NULL,
    name           text        NOT NULL,
    token          bytea       NOT NULL,
    expires_at     timestamptz,
    revoked_at     timestamptz,
    revoked_reason text,
    last_used_at   timestamptz,
    user_id        uuid        NOT NULL
        CONSTRAINT app_keys_users_app_keys
            REFERENCES users
            ON DELETE CASCADE
);

CREATE UNIQUE INDEX IF NOT EXISTS app_keys_token_key ON app_keys (token);
CREATE INDEX IF NOT EXISTS appkey_token ON app_keys (token);
CREATE INDEX IF NOT EXISTS appkey_user_id ON app_keys (user_id);
CREATE INDEX IF NOT EXISTS appkey_issuer_subject ON app_keys (issuer, subject);
CREATE INDEX IF NOT EXISTS appkey_revoked_at ON app_keys (revoked_at);

-- The collection selection and read/write limit are fixed at issuance and
-- never edited afterwards. They disappear with the key or the collection.
CREATE TABLE IF NOT EXISTS app_key_collections
(
    id         uuid PRIMARY KEY,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    access     text        NOT NULL,
    app_key_id uuid        NOT NULL
        CONSTRAINT app_key_collections_app_keys_collections
            REFERENCES app_keys
            ON DELETE CASCADE,
    group_id   uuid        NOT NULL
        CONSTRAINT app_key_collections_groups_app_key_collections
            REFERENCES groups
            ON DELETE CASCADE
);

CREATE UNIQUE INDEX IF NOT EXISTS appkeycollection_app_key_id_group_id
    ON app_key_collections (app_key_id, group_id);

CREATE INDEX IF NOT EXISTS appkeycollection_group_id
    ON app_key_collections (group_id);

-- Background exports remember the App key that started them so the worker and
-- download path can recheck that key and collection before publishing data.
ALTER TABLE exports ADD COLUMN app_key_id uuid;

CREATE INDEX IF NOT EXISTS export_app_key_id ON exports (app_key_id);

-- +goose Down
DROP INDEX IF EXISTS export_app_key_id;
ALTER TABLE exports DROP COLUMN app_key_id;
DROP INDEX IF EXISTS appkeycollection_group_id;
DROP INDEX IF EXISTS appkeycollection_app_key_id_group_id;
DROP TABLE IF EXISTS app_key_collections;
DROP INDEX IF EXISTS appkey_revoked_at;
DROP INDEX IF EXISTS appkey_issuer_subject;
DROP INDEX IF EXISTS appkey_user_id;
DROP INDEX IF EXISTS appkey_token;
DROP INDEX IF EXISTS app_keys_token_key;
DROP TABLE IF EXISTS app_keys;

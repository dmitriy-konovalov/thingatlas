-- +goose Up
-- Hosted App keys are standalone API credentials bound to one exact hosted
-- identity and local profile. Only the keyed hash of the secret is stored;
-- the raw bearer token is shown once at creation.
create table if not exists app_keys
(
    id             uuid     not null
        primary key,
    created_at     datetime not null,
    updated_at     datetime not null,
    issuer         text     not null,
    subject        text     not null,
    name           text     not null,
    token          blob     not null,
    expires_at     datetime,
    revoked_at     datetime,
    revoked_reason text,
    last_used_at   datetime,
    user_id        uuid     not null
        constraint app_keys_users_app_keys
            references users
            on delete cascade
);

create unique index if not exists app_keys_token_key
    on app_keys (token);

create index if not exists appkey_token
    on app_keys (token);

create index if not exists appkey_user_id
    on app_keys (user_id);

create index if not exists appkey_issuer_subject
    on app_keys (issuer, subject);

create index if not exists appkey_revoked_at
    on app_keys (revoked_at);

-- The collection selection and read/write limit are fixed at issuance and
-- never edited afterwards. They disappear with the key or the collection.
create table if not exists app_key_collections
(
    id           uuid     not null
        primary key,
    created_at   datetime not null,
    updated_at   datetime not null,
    access       text     not null,
    app_key_id   uuid     not null
        constraint app_key_collections_app_keys_collections
            references app_keys
            on delete cascade,
    group_id     uuid     not null
        constraint app_key_collections_groups_app_key_collections
            references groups
            on delete cascade
);

create unique index if not exists appkeycollection_app_key_id_group_id
    on app_key_collections (app_key_id, group_id);

create index if not exists appkeycollection_group_id
    on app_key_collections (group_id);

-- Background exports remember the App key that started them so the worker and
-- download path can recheck that key and collection before publishing data.
alter table exports add column app_key_id uuid;

create index if not exists export_app_key_id
    on exports (app_key_id);

-- +goose Down
drop index if exists export_app_key_id;
alter table exports drop column app_key_id;
drop index if exists appkeycollection_group_id;
drop index if exists appkeycollection_app_key_id_group_id;
drop table if exists app_key_collections;
drop index if exists appkey_revoked_at;
drop index if exists appkey_issuer_subject;
drop index if exists appkey_user_id;
drop index if exists appkey_token;
drop index if exists app_keys_token_key;
drop table if exists app_keys;

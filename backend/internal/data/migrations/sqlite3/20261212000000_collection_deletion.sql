-- +goose Up
-- A confirmed final ban closes every collection path immediately. The
-- independent lifecycle journal is its durable authority; this column lets the
-- working copy enforce the ban between journal replay and cleanup.
alter table groups add column deletion_confirmed_at datetime;

-- The deletion row keeps the operator-visible cleanup result after the
-- collection and its data are gone. The operation UUID resolves an exact retry.
create table if not exists collection_deletions (
    id uuid primary key,
    created_at datetime not null,
    updated_at datetime not null,
    operation_id uuid not null unique,
    collection_id uuid not null unique,
    reason text not null,
    requested_at datetime not null,
    confirmed_at datetime not null,
    status text not null default 'pending',
    attempts integer not null default 0,
    last_error text not null default '',
    completed_at datetime
);

create index if not exists collection_deletions_status
    on collection_deletions (status);

-- One operator procedure removes a hosted identity's own collections first,
-- then the external identity, and finally the local profile and memberships.
-- The record keeps the identity key and progress for a safe retry and blocks
-- new owned collections while it exists.
create table if not exists account_deletions (
    id uuid primary key,
    created_at datetime not null,
    updated_at datetime not null,
    operation_id uuid not null unique,
    issuer text not null,
    subject text not null,
    requested_at datetime not null,
    status text not null default 'collections_pending',
    identity_deleted_at datetime,
    local_deleted_at datetime,
    attempts integer not null default 0,
    last_error text not null default ''
);

create unique index if not exists account_deletions_identity
    on account_deletions (issuer, subject);

-- +goose Down
drop index if exists account_deletions_identity;
drop table if exists account_deletions;
drop index if exists collection_deletions_status;
drop table if exists collection_deletions;
alter table groups drop column deletion_confirmed_at;

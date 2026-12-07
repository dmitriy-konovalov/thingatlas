-- +goose Up
-- Hosted sessions bind the application token pair to the provider's identity
-- key and browser session identifier. Provider credentials stay server-side.
create table if not exists hosted_sessions
(
    id                  uuid     not null
        primary key,
    created_at          datetime not null,
    updated_at          datetime not null,
    user_id             uuid     not null
        constraint hosted_sessions_users_hosted_sessions
            references users
            on delete cascade,
    issuer              text     not null,
    subject             text     not null,
    sid                 text     not null,
    access_token        text     not null,
    id_token            text     not null,
    refresh_token       text     not null,
    access_expires_at   datetime not null,
    lease_until         datetime not null,
    lease_checked_at    datetime not null,
    revoked_at          datetime,
    revoked_reason      text
);

create index if not exists hostedsession_issuer_subject
    on hosted_sessions (issuer, subject);

create index if not exists hostedsession_issuer_sid
    on hosted_sessions (issuer, sid);

create index if not exists hostedsession_revoked_at
    on hosted_sessions (revoked_at);

-- Both the user token and its attachment token point at the same session so
-- one revocation ends every derived credential.
alter table auth_tokens add column session_id uuid;

create index if not exists authtokens_session_id
    on auth_tokens (session_id);

-- A validated back-channel logout token is remembered by (issuer, jti) so a
-- duplicate delivery has no further effect.
create table if not exists hosted_logout_receipts
(
    id         uuid     not null
        primary key,
    created_at datetime not null,
    updated_at datetime not null,
    issuer     text     not null,
    jti        text     not null
);

create unique index if not exists hostedlogoutreceipt_issuer_jti
    on hosted_logout_receipts (issuer, jti);

-- Exports started by a hosted session are checked against that session before
-- the worker commits or publishes the result.
alter table exports add column session_id uuid;

create index if not exists export_session_id
    on exports (session_id);

-- +goose Down
drop index if exists export_session_id;
alter table exports drop column session_id;
drop index if exists hostedlogoutreceipt_issuer_jti;
drop table if exists hosted_logout_receipts;
drop index if exists authtokens_session_id;
alter table auth_tokens drop column session_id;
drop index if exists hostedsession_revoked_at;
drop index if exists hostedsession_issuer_sid;
drop index if exists hostedsession_issuer_subject;
drop table if exists hosted_sessions;

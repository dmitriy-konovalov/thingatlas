-- +goose Up
-- Addressed invitations bind one offer to a hosted identity key or to a
-- verified email. Older and self-hosted invitations keep both recipient
-- fields empty and retain their previous behavior.
alter table group_invitation_tokens add column recipient_issuer text;
alter table group_invitation_tokens add column recipient_subject text;
alter table group_invitation_tokens add column recipient_email text;
alter table group_invitation_tokens add column role text not null default 'user';
alter table group_invitation_tokens add column revoked_at datetime;

-- A continuation is the opaque handle the cabinet receives during
-- registration. Only its hash is stored here; the browser holds the raw value
-- in a short-lived HttpOnly cookie.
create table if not exists hosted_invitation_continuations
(
    id            uuid     not null
        primary key,
    created_at    datetime not null,
    updated_at    datetime not null,
    handle        blob     not null,
    expires_at    datetime not null,
    used_at       datetime,
    invitation_id uuid     not null
        constraint hosted_invitation_continuations_group_invitation_tokens_invitation
            references group_invitation_tokens
            on delete cascade
);

create unique index if not exists hostedinvitationcontinuation_handle
    on hosted_invitation_continuations (handle);
create index if not exists hostedinvitationcontinuation_invitation_id
    on hosted_invitation_continuations (invitation_id);

-- A binding records the fresh OIDC claims captured for one invitation on one
-- hosted session. Email-addressed acceptance reads this record instead of the
-- profile's mutable email, and the record is consumed once.
create table if not exists hosted_invitation_bindings
(
    id             uuid     not null
        primary key,
    created_at     datetime not null,
    updated_at     datetime not null,
    email          text     not null,
    email_verified boolean  not null default false,
    expires_at     datetime not null,
    consumed_at    datetime,
    session_id     uuid     not null
        constraint hosted_invitation_bindings_hosted_sessions_session
            references hosted_sessions
            on delete cascade,
    invitation_id  uuid     not null
        constraint hosted_invitation_bindings_group_invitation_tokens_invitation
            references group_invitation_tokens
            on delete cascade
);

create unique index if not exists hostedinvitationbinding_session_id
    on hosted_invitation_bindings (session_id);
create index if not exists hostedinvitationbinding_invitation_id
    on hosted_invitation_bindings (invitation_id);

-- +goose Down
drop index if exists hostedinvitationbinding_invitation_id;
drop index if exists hostedinvitationbinding_session_id;
drop table if exists hosted_invitation_bindings;
drop index if exists hostedinvitationcontinuation_invitation_id;
drop index if exists hostedinvitationcontinuation_handle;
drop table if exists hosted_invitation_continuations;
alter table group_invitation_tokens drop column revoked_at;
alter table group_invitation_tokens drop column role;
alter table group_invitation_tokens drop column recipient_email;
alter table group_invitation_tokens drop column recipient_subject;
alter table group_invitation_tokens drop column recipient_issuer;

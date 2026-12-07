-- +goose Up
-- Operator preparation reserves a collection place for a known hosted identity
-- before its owner has signed in. The prepared collection instead of an owner
-- membership is what counts against the owner's allowance until the owner
-- confirms the one-time preparation invitation.
alter table groups add column provisioning_operation_id uuid;
alter table groups add column provisioning_issuer text not null default '';
alter table groups add column provisioning_subject text not null default '';
alter table groups add column provisioning_prepared_at datetime;
alter table groups add column preparation_confirmed_at datetime;

create unique index if not exists group_provisioning_operation_id
    on groups (provisioning_operation_id);

-- The one-time owner preparation link is a distinct purpose so it can never be
-- accepted as an ordinary member invitation.
alter table group_invitation_tokens add column purpose text not null default 'member';

-- +goose Down
alter table group_invitation_tokens drop column purpose;
drop index if exists group_provisioning_operation_id;
alter table groups drop column preparation_confirmed_at;
alter table groups drop column provisioning_prepared_at;
alter table groups drop column provisioning_subject;
alter table groups drop column provisioning_issuer;
alter table groups drop column provisioning_operation_id;

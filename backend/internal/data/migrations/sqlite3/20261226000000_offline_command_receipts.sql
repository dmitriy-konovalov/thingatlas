-- +goose Up
-- Durable offline command receipts bind one client command identifier to the
-- exact canonical content, replay epoch, membership incarnation and full result
-- body in the same transaction as the business effect. Rows disappear with
-- their collection.
create table if not exists offline_command_receipts
(
    id                    uuid     not null
        primary key,
    created_at            datetime not null,
    updated_at            datetime not null,
    group_id              uuid     not null
        constraint offline_command_receipts_groups_offline_command_receipts
            references groups
            on delete cascade,
    principal_id          uuid     not null,
    command_id            uuid     not null,
    content_hash          text     not null,
    command_type          text     not null,
    instance_epoch        text     not null,
    membership_id         text     not null,
    status                text     not null default 'applied',
    accepted_at           datetime not null,
    replay_window_ends_at datetime not null,
    state_revision        bigint   not null default 0,
    result_body           text     not null
);

create unique index if not exists offlinecommandreceipt_group_id_principal_id_command_id
    on offline_command_receipts (group_id, principal_id, command_id);

create index if not exists offlinecommandreceipt_group_id
    on offline_command_receipts (group_id);

-- +goose Down
drop index if exists offlinecommandreceipt_group_id;
drop index if exists offlinecommandreceipt_group_id_principal_id_command_id;
drop table if exists offline_command_receipts;

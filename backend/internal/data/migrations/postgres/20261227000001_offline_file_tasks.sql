-- +goose Up
-- Durable file side effects for offline commands. Paths are relative blob
-- keys inside the collection; rows cascade with their collection.
create table if not exists offline_file_tasks
(
    id           uuid        not null
        primary key,
    created_at   timestamptz not null,
    updated_at   timestamptz not null,
    group_id     uuid        not null
        constraint offline_file_tasks_groups_offline_file_tasks
            references groups
            on delete cascade,
    principal_id uuid        not null,
    command_id   uuid        not null,
    kind         varchar     not null
        constraint offlinefiletask_kind_check
            check (kind in ('verify_duplicate', 'cleanup_duplicate', 'cleanup_delete')),
    paths        json
);

create unique index if not exists offlinefiletask_group_id_principal_id_command_id_kind
    on offline_file_tasks (group_id, principal_id, command_id, kind);

create index if not exists offlinefiletask_group_id
    on offline_file_tasks (group_id);

-- +goose Down
drop index if exists offlinefiletask_group_id;
drop index if exists offlinefiletask_group_id_principal_id_command_id_kind;
drop table if exists offline_file_tasks;

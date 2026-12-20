-- +goose Up
-- Durable MCP batch command records bind an idempotency identifier to the
-- exact command content, the frozen selection and the recorded result. Rows
-- disappear with the App key or collection they belong to.
create table if not exists mcp_batch_commands
(
    id                    uuid        not null
        primary key,
    created_at            timestamptz not null,
    updated_at            timestamptz not null,
    app_key_id            uuid        not null
        constraint mcp_batch_commands_app_keys_mcp_batch_commands
            references app_keys
            on delete cascade,
    group_id              uuid        not null
        constraint mcp_batch_commands_groups_mcp_batch_commands
            references groups
            on delete cascade,
    command_id            uuid        not null,
    request_hash          varchar     not null,
    status                varchar     not null default 'previewed',
    selection_ids         json,
    matched               bigint      not null default 0,
    changed               bigint      not null default 0,
    unchanged             bigint      not null default 0,
    confirmation_required boolean     not null default false
);

create unique index if not exists mcpbatchcommand_app_key_id_group_id_command_id
    on mcp_batch_commands (app_key_id, group_id, command_id);

create index if not exists mcpbatchcommand_group_id
    on mcp_batch_commands (group_id);

create index if not exists mcpbatchcommand_app_key_id
    on mcp_batch_commands (app_key_id);

-- +goose Down
drop index if exists mcpbatchcommand_app_key_id;
drop index if exists mcpbatchcommand_group_id;
drop index if exists mcpbatchcommand_app_key_id_group_id_command_id;
drop table if exists mcp_batch_commands;

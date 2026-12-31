-- +goose Up
-- Append-only entity history journal. Rows are written in the same transaction
-- as the change they describe, never updated individually, and disappear by
-- cascade with their entity or collection. Actor identifiers are snapshots
-- without foreign keys so past events stay readable after deletion.
create table if not exists entity_history_events
(
    id            uuid        not null
        primary key,
    group_id      uuid        not null
        constraint entity_history_events_groups_entity_history_events
            references groups
            on delete cascade,
    entity_id     uuid        not null
        constraint entity_history_events_entities_entity
            references entities
            on delete cascade,
    revision_id   uuid        not null,
    occurred_at   timestamptz not null,
    kind          varchar     not null
        constraint entityhistoryevent_kind_check
            check (kind in ('created', 'moved', 'updated', 'imported', 'duplicated')),
    source        varchar     not null
        constraint entityhistoryevent_source_check
            check (source in ('web', 'api', 'mcp', 'offline', 'import', 'system')),
    actor_user_id uuid,
    actor_name    varchar     not null,
    actor_kind    varchar     not null
        constraint entityhistoryevent_actor_kind_check
            check (actor_kind in ('user', 'system')),
    app_key_id    uuid,
    payload       jsonb       not null
);

create index if not exists entityhistoryevent_group_id_entity_id_occurred_at_id
    on entity_history_events (group_id, entity_id, occurred_at, id);

create index if not exists entityhistoryevent_group_id_occurred_at_id
    on entity_history_events (group_id, occurred_at, id);

-- +goose Down
drop index if exists entityhistoryevent_group_id_occurred_at_id;
drop index if exists entityhistoryevent_group_id_entity_id_occurred_at_id;
drop table if exists entity_history_events;

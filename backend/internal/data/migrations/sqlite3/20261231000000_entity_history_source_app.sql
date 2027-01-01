-- +goose Up
-- Changes made in the application, including online PWA edits and commands
-- accepted from the offline write queue, now use source app instead of the
-- retired offline value. SQLite cannot alter a CHECK constraint in place, so
-- rebuild the table with its indexes, cascades and rows preserved.
create table entity_history_events_new
(
    id            uuid     not null
        primary key,
    group_id      uuid     not null
        constraint entity_history_events_groups_entity_history_events
            references groups
            on delete cascade,
    entity_id     uuid     not null
        constraint entity_history_events_entities_entity
            references entities
            on delete cascade,
    revision_id   uuid     not null,
    occurred_at   datetime not null,
    kind          text     not null
        constraint entityhistoryevent_kind_check
            check (kind in ('created', 'moved', 'updated', 'imported', 'duplicated')),
    source        text     not null
        constraint entityhistoryevent_source_check
            check (source in ('web', 'api', 'mcp', 'app', 'import', 'system')),
    actor_user_id uuid,
    actor_name    text     not null,
    actor_kind    text     not null
        constraint entityhistoryevent_actor_kind_check
            check (actor_kind in ('user', 'system')),
    app_key_id    uuid,
    payload       json     not null
);

insert into entity_history_events_new (
    id, group_id, entity_id, revision_id, occurred_at, kind, source,
    actor_user_id, actor_name, actor_kind, app_key_id, payload
)
select
    id, group_id, entity_id, revision_id, occurred_at, kind,
    case when source = 'offline' then 'app' else source end,
    actor_user_id, actor_name, actor_kind, app_key_id, payload
from entity_history_events;

drop table entity_history_events;

alter table entity_history_events_new rename to entity_history_events;

create index if not exists entityhistoryevent_group_id_entity_id_occurred_at_id
    on entity_history_events (group_id, entity_id, occurred_at, id);

create index if not exists entityhistoryevent_group_id_occurred_at_id
    on entity_history_events (group_id, occurred_at, id);

-- +goose Down
-- Restore the retired offline source so a downgraded server can read every
-- application event with its previous enum value.
create table entity_history_events_old
(
    id            uuid     not null
        primary key,
    group_id      uuid     not null
        constraint entity_history_events_groups_entity_history_events
            references groups
            on delete cascade,
    entity_id     uuid     not null
        constraint entity_history_events_entities_entity
            references entities
            on delete cascade,
    revision_id   uuid     not null,
    occurred_at   datetime not null,
    kind          text     not null
        constraint entityhistoryevent_kind_check
            check (kind in ('created', 'moved', 'updated', 'imported', 'duplicated')),
    source        text     not null
        constraint entityhistoryevent_source_check
            check (source in ('web', 'api', 'mcp', 'offline', 'import', 'system')),
    actor_user_id uuid,
    actor_name    text     not null,
    actor_kind    text     not null
        constraint entityhistoryevent_actor_kind_check
            check (actor_kind in ('user', 'system')),
    app_key_id    uuid,
    payload       json     not null
);

insert into entity_history_events_old (
    id, group_id, entity_id, revision_id, occurred_at, kind, source,
    actor_user_id, actor_name, actor_kind, app_key_id, payload
)
select
    id, group_id, entity_id, revision_id, occurred_at, kind,
    case when source = 'app' then 'offline' else source end,
    actor_user_id, actor_name, actor_kind, app_key_id, payload
from entity_history_events;

drop table entity_history_events;

alter table entity_history_events_old rename to entity_history_events;

create index if not exists entityhistoryevent_group_id_entity_id_occurred_at_id
    on entity_history_events (group_id, entity_id, occurred_at, id);

create index if not exists entityhistoryevent_group_id_occurred_at_id
    on entity_history_events (group_id, occurred_at, id);

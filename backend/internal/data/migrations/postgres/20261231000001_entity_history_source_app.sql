-- +goose Up
-- Changes made in the application, including online PWA edits and commands
-- accepted from the offline write queue, now use source app instead of the
-- retired offline value.
alter table entity_history_events
    drop constraint if exists entityhistoryevent_source_check;

update entity_history_events
set source = 'app'
where source = 'offline';

alter table entity_history_events
    add constraint entityhistoryevent_source_check
        check (source in ('web', 'api', 'mcp', 'app', 'import', 'system'));

-- +goose Down
-- Restore the retired offline source so a downgraded server can read every
-- application event with its previous enum value.
alter table entity_history_events
    drop constraint if exists entityhistoryevent_source_check;

update entity_history_events
set source = 'offline'
where source = 'app';

alter table entity_history_events
    add constraint entityhistoryevent_source_check
        check (source in ('web', 'api', 'mcp', 'offline', 'import', 'system'));

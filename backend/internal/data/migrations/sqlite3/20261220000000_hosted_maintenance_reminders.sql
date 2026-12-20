-- +goose Up
-- Maintenance email reminders are an opt-in hosted collection setting and are
-- off for every existing collection. The delivery table records one morning
-- summary per collection and deployment-local calendar day so a claimed,
-- accepted or unknown outcome can never be attempted twice.
ALTER TABLE groups ADD COLUMN maintenance_reminders_enabled boolean NOT NULL DEFAULT false;

create table if not exists hosted_maintenance_reminders
(
    id         uuid     not null
        primary key,
    created_at datetime not null,
    updated_at datetime not null,
    group_id   uuid     not null
        constraint hosted_maintenance_reminders_groups_maintenance_reminders
            references groups
            on delete cascade,
    local_date text     not null,
    status     text     not null default 'sending',
    attempts   integer  not null default 0,
    last_code  text
);

create unique index if not exists hostedmaintenancereminder_group_id_local_date
    on hosted_maintenance_reminders (group_id, local_date);

create index if not exists hostedmaintenancereminder_group_id_status
    on hosted_maintenance_reminders (group_id, status);

-- +goose Down
drop index if exists hostedmaintenancereminder_group_id_status;
drop index if exists hostedmaintenancereminder_group_id_local_date;
drop table if exists hosted_maintenance_reminders;
ALTER TABLE groups DROP COLUMN maintenance_reminders_enabled;

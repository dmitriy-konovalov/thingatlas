-- +goose Up
-- Maintenance email reminders are an opt-in hosted collection setting and are
-- off for every existing collection. The delivery table records one morning
-- summary per collection and deployment-local calendar day so a claimed,
-- accepted or unknown outcome can never be attempted twice.
ALTER TABLE groups ADD COLUMN maintenance_reminders_enabled boolean NOT NULL DEFAULT false;

CREATE TABLE IF NOT EXISTS hosted_maintenance_reminders
(
    id         uuid PRIMARY KEY,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    group_id   uuid        NOT NULL
        CONSTRAINT hosted_maintenance_reminders_groups_maintenance_reminders
            REFERENCES groups
            ON DELETE CASCADE,
    local_date text        NOT NULL,
    status     text        NOT NULL DEFAULT 'sending',
    attempts   integer     NOT NULL DEFAULT 0,
    last_code  text
);

CREATE UNIQUE INDEX IF NOT EXISTS hostedmaintenancereminder_group_id_local_date
    ON hosted_maintenance_reminders (group_id, local_date);

CREATE INDEX IF NOT EXISTS hostedmaintenancereminder_group_id_status
    ON hosted_maintenance_reminders (group_id, status);

-- +goose Down
DROP INDEX IF EXISTS hostedmaintenancereminder_group_id_status;
DROP INDEX IF EXISTS hostedmaintenancereminder_group_id_local_date;
DROP TABLE IF EXISTS hosted_maintenance_reminders;
ALTER TABLE groups DROP COLUMN maintenance_reminders_enabled;

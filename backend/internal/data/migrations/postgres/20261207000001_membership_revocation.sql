-- +goose Up
-- UserGroup.membership_id identifies one membership incarnation. Rows created
-- before this migration keep NULL and are revoked as legacy memberships; new
-- memberships receive a fresh UUID from Ent so a later reinvite is a distinct
-- incarnation.
ALTER TABLE "user_groups" ADD COLUMN "membership_id" uuid;

-- +goose Down
ALTER TABLE "user_groups" DROP COLUMN "membership_id";

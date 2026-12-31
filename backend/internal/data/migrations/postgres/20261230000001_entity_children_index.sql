-- +goose Up
-- Entity history implicit moves walk descendant subtrees by parent edge.
-- Index entity_children so the recursive subtree query does not scan the
-- whole entities table.
CREATE INDEX IF NOT EXISTS "idx_entities_children"
    ON "entities" ("entity_children");

-- +goose Down
DROP INDEX IF EXISTS "idx_entities_children";

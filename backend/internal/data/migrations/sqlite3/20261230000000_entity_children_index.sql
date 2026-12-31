-- +goose Up
-- Entity history implicit moves walk descendant subtrees by parent edge.
-- Index entity_children so the recursive subtree query does not scan the
-- whole entities table.
create index if not exists idx_entities_children
    on entities (entity_children);

-- +goose Down
drop index if exists idx_entities_children;

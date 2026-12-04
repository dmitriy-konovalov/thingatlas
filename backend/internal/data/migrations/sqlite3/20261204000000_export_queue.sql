-- +goose Up
-- Older builds allowed several pending or running exports per collection.
-- Keep the newest unfinished one and fail the rest so the unique index below
-- can be created without discarding history.
UPDATE exports
SET status = 'failed',
    error  = 'superseded by a newer export'
WHERE kind = 'export'
  AND status IN ('pending', 'running')
  AND id NOT IN (
    SELECT id
    FROM (
      SELECT id,
             ROW_NUMBER() OVER (
               PARTITION BY group_id
               ORDER BY created_at DESC, id DESC
             ) AS rn
      FROM exports
      WHERE kind = 'export'
        AND status IN ('pending', 'running')
    ) ranked
    WHERE ranked.rn = 1
  );

-- A collection may have at most one unfinished export. Completed and failed
-- rows stay out of the index so a new export can start after a failure.
CREATE UNIQUE INDEX IF NOT EXISTS exports_one_unfinished_per_group
    ON exports (group_id)
    WHERE kind = 'export' AND status IN ('pending', 'running');

-- +goose Down
DROP INDEX IF EXISTS exports_one_unfinished_per_group;

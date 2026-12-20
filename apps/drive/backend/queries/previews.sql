-- name: GetPreview :one
SELECT * FROM previews WHERE version_id = $1;

-- name: AskPreview :one
-- A preview to make, unless there is one already.
INSERT INTO previews (version_id) VALUES ($1)
ON CONFLICT (version_id) DO UPDATE SET version_id = EXCLUDED.version_id
RETURNING *;

-- name: ClaimPreview :one
-- The next preview to make: waiting, or left half made by a Drive that stopped, a few times at most.
UPDATE previews SET state = 'working', attempts = attempts + 1, updated_at = now()
WHERE version_id = (
  SELECT p.version_id FROM previews p
  WHERE p.state = 'pending' OR (p.state = 'working' AND p.updated_at < @stale AND p.attempts < 3)
  ORDER BY p.updated_at LIMIT 1 FOR UPDATE SKIP LOCKED)
RETURNING *;

-- name: PreviewSource :one
SELECT v.object_key, v.size, v.scan, i.name FROM versions v JOIN items i ON i.id = v.item_id WHERE v.id = $1;

-- name: PreviewReady :execrows
UPDATE previews SET state = 'ready', object_key = @object_key, size = @size, reason = '', updated_at = now()
WHERE version_id = @version_id AND state = 'working';

-- name: PreviewFailed :execrows
-- A failure that may pass goes back to waiting, at most three tries in all; any other ends it.
UPDATE previews SET state = CASE WHEN sqlc.arg(again)::boolean AND attempts < 3 THEN 'pending' ELSE 'failed' END,
  reason = sqlc.arg(reason)::text, updated_at = now()
WHERE version_id = sqlc.arg(version_id) AND state = 'working';

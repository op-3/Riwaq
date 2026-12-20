-- name: ClaimScan :one
-- Takes the next version waiting for the scanner, for a while: a Drive that stops leaves it to be taken again.
UPDATE versions SET scan_after = @lease::timestamptz
WHERE id = (SELECT v.id FROM versions v WHERE v.scan = 'pending' AND (v.scan_after IS NULL OR v.scan_after <= @now::timestamptz)
            ORDER BY v.scan_after NULLS FIRST, v.created_at LIMIT 1 FOR UPDATE SKIP LOCKED)
RETURNING id, item_id, object_key, size;

-- name: ScanDone :execrows
UPDATE versions SET scan = @scan, scan_result = @scan_result, scanned_at = now(), scan_after = NULL
WHERE id = @id AND scan = 'pending';

-- name: ScanLater :exec
-- The scanner did not answer: the version waits, locked, and is tried again later.
UPDATE versions SET scan_tries = scan_tries + 1, scan_after = @after WHERE id = @id AND scan = 'pending';

-- name: ScanCounts :one
SELECT
  count(*) FILTER (WHERE scan = 'pending')::bigint AS pending,
  count(*) FILTER (WHERE scan = 'infected')::bigint AS infected,
  count(*) FILTER (WHERE scan = 'failed')::bigint AS failed,
  count(*) FILTER (WHERE scan = 'clean')::bigint AS clean,
  coalesce(min(created_at) FILTER (WHERE scan = 'pending'), now())::timestamptz AS oldest_pending -- meaningful when some are pending
FROM versions;

-- name: Quarantined :many
-- What the scanner found or could not check, newest first: names and places, never contents.
SELECT v.id AS version_id, v.n, v.size, v.scan, v.scan_result, v.scanned_at, v.created_by, i.id AS item_id, i.name, i.owner_id, i.trashed_at,
  sp.id AS space_id, sp.kind AS space_kind, sp.name AS space_name
FROM versions v JOIN items i ON i.id = v.item_id JOIN spaces sp ON sp.id = i.space_id
WHERE v.scan IN ('infected', 'failed') ORDER BY v.scanned_at DESC, v.id LIMIT @n;

-- name: ScanTries :one
SELECT scan_tries FROM versions WHERE id = $1;

-- name: VersionScans :many
SELECT id, scan FROM versions WHERE id = ANY(@ids::uuid[]) AND scan <> 'none' AND scan <> 'clean';

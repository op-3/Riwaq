-- name: UpdateSettings :one
SELECT * FROM update_settings WHERE id;

-- name: PutUpdateSettings :exec
UPDATE update_settings SET channel = @channel, automatic = @automatic, window_day = @window_day, window_at = @window_at, window_hours = @window_hours,
  look = coalesce(sqlc.narg(look)::boolean, look) WHERE id;

-- name: RecordCheck :exec
UPDATE update_settings SET checked_at = @checked_at, check_state = @check_state, etag = @etag, retry_after = @retry_after WHERE id;

-- name: PlanUpdate :exec
UPDATE update_settings SET planned_version = $1, planned_at = $2, planned_by = $3, planned_key = $4 WHERE id;

-- name: ListReleases :many
SELECT version, tag, channel, published, manifest, signature, verified, problem, found_at FROM releases ORDER BY published DESC;

-- name: GetRelease :one
SELECT * FROM releases WHERE version = $1;

-- name: PutRelease :exec
INSERT INTO releases (version, tag, channel, published, manifest, signature, verified, problem)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (version) DO UPDATE SET tag = excluded.tag, channel = excluded.channel, published = excluded.published,
  manifest = excluded.manifest, signature = excluded.signature, verified = excluded.verified, problem = excluded.problem;

-- name: HasRelease :one
SELECT EXISTS (SELECT 1 FROM releases WHERE version = $1 AND (verified OR problem <> ''));

-- name: OrganizationTimeZone :one
SELECT coalesce((SELECT time_zone FROM organization), 'UTC')::text;

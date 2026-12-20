-- name: GetSetting :one
SELECT value, sealed, updated_at FROM settings WHERE key = $1;

-- name: LockSetting :exec
-- Serializes read-then-write changes to one setting.
SELECT pg_advisory_xact_lock(hashtext('riwaq.setting.' || @key::text));

-- name: SaveSetting :exec
INSERT INTO settings (key, value, sealed, updated_by) VALUES (@key, @value, @sealed, @updated_by)
ON CONFLICT (key) DO UPDATE SET value = excluded.value, sealed = excluded.sealed, updated_by = excluded.updated_by, updated_at = now(), version = settings.version + 1;

-- name: HasSetting :one
SELECT EXISTS (SELECT 1 FROM settings WHERE key = $1);

-- name: EventsRead :one
-- How far Keycloak's events have been read, in milliseconds.
SELECT coalesce((SELECT (value->>'at')::bigint FROM settings WHERE key = 'identity.events'), 0)::bigint;

-- name: SetEventsRead :exec
INSERT INTO settings (key, value) VALUES ('identity.events', jsonb_build_object('at', @at::bigint))
ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = now() WHERE (settings.value->>'at')::bigint < @at;

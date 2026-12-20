-- Figures for Admin's Drive pages: names, sizes and counts, never contents.

-- name: AdminTotals :one
SELECT
  (SELECT count(*) FROM items WHERE kind = 'file' AND trashed_at IS NULL)::bigint AS files,
  (SELECT count(*) FROM items WHERE kind = 'file' AND created_at >= @since::timestamptz)::bigint AS files_added,
  (SELECT coalesce(sum(size), 0) FROM items WHERE kind = 'file' AND trashed_at IS NULL)::bigint AS current_bytes,
  (SELECT coalesce(sum(size), 0) FROM items WHERE kind = 'file' AND trashed_at IS NOT NULL)::bigint AS trash_bytes,
  (SELECT coalesce(sum(v.size), 0) FROM versions v JOIN items i ON i.id = v.item_id WHERE i.version_id IS DISTINCT FROM v.id)::bigint AS old_version_bytes,
  (SELECT coalesce(sum(size), 0) FROM previews WHERE state = 'ready')::bigint AS preview_bytes,
  (SELECT coalesce(sum(used_bytes), 0) FROM spaces)::bigint AS used_bytes,
  (SELECT coalesce(sum(reserved_bytes), 0) FROM spaces)::bigint AS reserved_bytes,
  (SELECT count(*) FROM spaces WHERE kind = 'shared')::bigint AS shared_drives,
  (SELECT count(*) FROM links WHERE expires_at IS NULL OR expires_at > @now::timestamptz)::bigint AS links,
  (SELECT count(*) FROM links WHERE audience = 'outside' AND (expires_at IS NULL OR expires_at > @now::timestamptz))::bigint AS outside_links,
  (SELECT count(*) FROM links WHERE expires_at IS NULL)::bigint AS links_without_end,
  (SELECT count(*) FROM shares WHERE until IS NULL OR until > @now::timestamptz)::bigint AS shares;

-- name: AdminByMime :many
SELECT mime, coalesce(sum(size), 0)::bigint AS bytes, count(*)::bigint AS files FROM items
WHERE kind = 'file' AND trashed_at IS NULL GROUP BY mime;

-- name: AdminPeople :many
-- Each person's own drive, largest first.
SELECT id, used_bytes, reserved_bytes FROM spaces WHERE kind = 'personal' ORDER BY used_bytes DESC, id LIMIT @n;

-- name: AdminDrives :many
SELECT sp.id, sp.name, sp.quota_bytes, sp.used_bytes, sp.created_at, sp.created_by,
  (SELECT count(*) FROM members m WHERE m.space_id = sp.id)::bigint AS members,
  coalesce((SELECT array_agg(m.principal_id ORDER BY m.added_at) FROM members m WHERE m.space_id = sp.id AND m.kind = 'person' AND m.role = 4), '{}')::uuid[] AS managers,
  (SELECT count(*) FROM links l JOIN items i ON i.id = l.item_id WHERE i.space_id = sp.id AND l.audience = 'outside'
     AND (l.expires_at IS NULL OR l.expires_at > @now::timestamptz))::bigint AS outside_links
FROM spaces sp WHERE sp.kind = 'shared' ORDER BY sp.used_bytes DESC, sp.name, sp.id;

-- name: RecordUsage :exec
INSERT INTO usage_days (day, bytes, files) VALUES (@day, @bytes, @files)
ON CONFLICT (day) DO UPDATE SET bytes = excluded.bytes, files = excluded.files;

-- name: UsageDays :many
SELECT * FROM usage_days WHERE day >= @since::date ORDER BY day;

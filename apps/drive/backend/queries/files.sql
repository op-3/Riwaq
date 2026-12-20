-- name: EnsurePersonalSpace :exec
INSERT INTO spaces (id, kind, created_by) VALUES ($1, 'personal', $1) ON CONFLICT (id) DO NOTHING;

-- name: GetSpace :one
SELECT * FROM spaces WHERE id = $1;

-- name: LockSpace :one
-- Storage counts change only while this lock is held.
SELECT * FROM spaces WHERE id = $1 FOR UPDATE;

-- name: Reserve :exec
UPDATE spaces SET reserved_bytes = reserved_bytes + @bytes WHERE id = @id;

-- name: Release :exec
UPDATE spaces SET reserved_bytes = greatest(reserved_bytes - @bytes, 0) WHERE id = @id;

-- name: UseStorage :exec
-- What an upload reserved becomes used.
UPDATE spaces SET reserved_bytes = greatest(reserved_bytes - @reserved, 0), used_bytes = used_bytes + @used WHERE id = @id;

-- name: FreeStorage :exec
UPDATE spaces SET used_bytes = greatest(used_bytes - @bytes, 0) WHERE id = @id;

-- name: TotalStorage :one
-- Every space together, for the organization's quota.
SELECT coalesce(sum(used_bytes + reserved_bytes), 0)::bigint FROM spaces;

-- name: GetItem :one
SELECT * FROM items WHERE id = $1;

-- name: LockItem :one
SELECT * FROM items WHERE id = $1 FOR UPDATE;

-- name: Children :many
-- One page of a folder (or of the top of a space): folders first, then in the order asked for.
SELECT * FROM items
WHERE space_id = @space_id AND parent_id IS NOT DISTINCT FROM sqlc.narg(parent_id)::uuid AND trashed_at IS NULL
ORDER BY kind <> 'folder',
  CASE WHEN @sort::text = 'name' AND NOT @descending::bool THEN name_key END,
  CASE WHEN @sort::text = 'name' AND @descending::bool THEN name_key END DESC,
  CASE WHEN @sort::text = 'size' AND NOT @descending::bool THEN size END,
  CASE WHEN @sort::text = 'size' AND @descending::bool THEN size END DESC,
  CASE WHEN @sort::text = 'modified' AND NOT @descending::bool THEN modified_at END,
  CASE WHEN @sort::text = 'modified' AND @descending::bool THEN modified_at END DESC,
  id
LIMIT @n OFFSET @skip;

-- name: CountChildren :one
SELECT count(*) FROM items WHERE parent_id = $1 AND trashed_at IS NULL;

-- name: NameTaken :one
SELECT EXISTS (SELECT 1 FROM items WHERE space_id = @space_id AND parent_id IS NOT DISTINCT FROM sqlc.narg(parent_id)::uuid
  AND name_key = casefold(normalize(@name::text, NFKC)) AND trashed_at IS NULL AND id IS DISTINCT FROM sqlc.narg(except_id)::uuid);

-- name: NamesLike :many
-- The names already used in a place that start like this one, to find a free "name (2)".
SELECT name FROM items WHERE space_id = @space_id AND parent_id IS NOT DISTINCT FROM sqlc.narg(parent_id)::uuid
  AND trashed_at IS NULL AND name_key LIKE casefold(normalize(@stem::text, NFKC)) || '%';

-- name: Ancestors :many
-- From the item up to the top of its space, the item first.
WITH RECURSIVE up AS (
  SELECT i.id, i.parent_id, i.name, i.kind, 0 AS depth FROM items i WHERE i.id = $1
  UNION ALL
  SELECT p.id, p.parent_id, p.name, p.kind, up.depth + 1 FROM items p JOIN up ON p.id = up.parent_id
)
SELECT id, parent_id, name, kind FROM up ORDER BY depth;

-- name: IsInside :one
-- Whether the place is the item itself or lies inside it: a folder can't be moved there.
WITH RECURSIVE up AS (
  SELECT s.id, s.parent_id FROM items s WHERE s.id = @place::uuid
  UNION ALL
  SELECT p.id, p.parent_id FROM items p JOIN up ON p.id = up.parent_id
)
SELECT EXISTS (SELECT 1 FROM up WHERE up.id = @item::uuid);

-- name: Descendants :many
-- Everything inside a folder, at any depth, that is not already in the trash on its own.
WITH RECURSIVE down AS (
  SELECT r.id FROM items r WHERE r.id = @root::uuid
  UNION ALL
  SELECT c.id FROM items c JOIN down ON c.parent_id = down.id WHERE c.trashed_at IS NULL OR c.trash_root = @trash_root::uuid
)
SELECT i.* FROM items i JOIN down ON down.id = i.id;

-- name: CreateItem :one
INSERT INTO items (id, space_id, parent_id, kind, name, owner_id, version_id, size, mime, created_by, modified_by)
VALUES (@id, @space_id, sqlc.narg(parent_id), @kind, @name, @owner_id, sqlc.narg(version_id), @size, @mime, @by, @by)
RETURNING *;

-- name: CreateVersion :one
-- A copy of contents keeps their scan: the same bytes were checked.
INSERT INTO versions (id, item_id, n, object_key, size, sha256, parts, mime, created_by, scan, scan_result, scanned_at)
VALUES (@id, @item_id, (SELECT coalesce(max(n), 0) + 1 FROM versions WHERE item_id = @item_id), @object_key, @size, @sha256, @parts, @mime, @by,
  @scan, @scan_result, sqlc.narg(scanned_at))
RETURNING *;

-- name: SetCurrentVersion :one
UPDATE items SET version_id = @version_id, size = @size, mime = @mime, modified_at = now(), modified_by = @by WHERE id = @id RETURNING *;

-- name: Versions :many
SELECT * FROM versions WHERE item_id = $1 ORDER BY n DESC;

-- name: GetVersion :one
SELECT * FROM versions WHERE id = $1;

-- name: Rename :one
UPDATE items SET name = @name, modified_at = now(), modified_by = @by WHERE id = @id RETURNING *;

-- name: Move :one
UPDATE items SET parent_id = sqlc.narg(parent_id), modified_at = now(), modified_by = @by WHERE id = @id RETURNING *;

-- name: TrashItems :exec
UPDATE items SET trashed_at = @at, trashed_by = @by, trash_root = @root WHERE id = ANY(@ids::uuid[]) AND trashed_at IS NULL;

-- name: TrashedWith :many
SELECT * FROM items WHERE trash_root = $1;

-- name: RestoreItems :exec
UPDATE items SET trashed_at = NULL, trashed_by = NULL, trash_root = NULL WHERE trash_root = $1;

-- name: RestoreTo :one
-- The item put back, in another place or under another name when its own is not free.
UPDATE items SET parent_id = sqlc.narg(parent_id), name = @name WHERE id = @id RETURNING *;

-- name: Trash :many
-- One space's trash: what was put there, newest first.
SELECT * FROM items WHERE space_id = @space_id AND trashed_at IS NOT NULL AND trash_root = id
  AND (sqlc.narg(before)::timestamptz IS NULL OR (trashed_at, id) < (sqlc.narg(before)::timestamptz, @before_id::uuid))
ORDER BY trashed_at DESC, id DESC LIMIT @n;

-- name: ExpiredTrash :many
SELECT * FROM items WHERE trashed_at < @before AND trash_root = id ORDER BY trashed_at LIMIT @n;

-- name: ObjectsOf :many
-- The versions of these items, to let go of their contents.
SELECT v.* FROM versions v WHERE v.item_id = ANY(@ids::uuid[]);

-- name: UnlinkItems :exec
-- Before deleting items together: their references to each other go first, so the order does not matter.
UPDATE items SET parent_id = NULL, version_id = NULL, trash_root = NULL WHERE id = ANY(@ids::uuid[]);

-- name: DeleteItems :exec
DELETE FROM items WHERE id = ANY(@ids::uuid[]);

-- name: UploadsInto :many
-- Uploads still on their way into these folders, or adding a version to these files.
SELECT * FROM uploads WHERE parent_id = ANY(@ids::uuid[]) OR item_id = ANY(@ids::uuid[]);

-- name: OrganizationLock :exec
-- Taken while the organization's quota is checked and storage reserved, so that two spaces can't together pass it.
SELECT pg_advisory_xact_lock(7262626);

-- name: QueueObject :exec
INSERT INTO object_trash (object_key, storage_upload) VALUES (@object_key, @storage_upload) ON CONFLICT (object_key) DO NOTHING;

-- name: QueuedObjects :many
SELECT * FROM object_trash ORDER BY queued_at LIMIT $1;

-- name: ObjectRemoved :exec
DELETE FROM object_trash WHERE object_key = $1;

-- name: SetFavorite :exec
INSERT INTO favorites (user_id, item_id) VALUES ($1, $2) ON CONFLICT DO NOTHING;

-- name: UnsetFavorite :exec
DELETE FROM favorites WHERE user_id = $1 AND item_id = $2;

-- name: FavoriteOf :many
SELECT item_id FROM favorites WHERE user_id = @user_id AND item_id = ANY(@ids::uuid[]);

-- name: Favorites :many
SELECT i.* FROM favorites f JOIN items i ON i.id = f.item_id
WHERE f.user_id = @user_id AND i.trashed_at IS NULL ORDER BY f.created_at DESC LIMIT @n;

-- name: Recent :many
-- Files of a space changed most recently.
SELECT * FROM items WHERE space_id = @space_id AND kind = 'file' AND trashed_at IS NULL ORDER BY modified_at DESC, id LIMIT @n;

-- name: Search :many
-- Names in the given spaces that contain the words, with the filters asked for; best matches first. An empty query
-- matches every name, so the filters work alone. mime_prefixes: "image/", "application/pdf", ... (any matches);
-- with_folders adds folders to the types. Trashed items only from trash_spaces (the person's own trash and the
-- drives they manage). Who may see each item is decided afterwards, item by item.
SELECT * FROM items
WHERE space_id = ANY(@space_ids::uuid[])
  AND (trashed_at IS NULL OR (@include_trash::boolean AND space_id = ANY(@trash_spaces::uuid[])))
  AND name_key LIKE '%' || replace(replace(replace(casefold(normalize(@q::text, NFKC)), '\', '\\'), '%', '\%'), '_', '\_') || '%'
  AND (NOT @typed::boolean
    OR (@with_folders::boolean AND kind = 'folder')
    OR (kind = 'file' AND mime LIKE ANY(SELECT p || '%' FROM unnest(@mime_prefixes::text[]) p)))
  AND (sqlc.narg(modified_after)::timestamptz IS NULL OR modified_at >= sqlc.narg(modified_after))
  AND (sqlc.narg(modified_before)::timestamptz IS NULL OR modified_at < sqlc.narg(modified_before))
  AND (sqlc.narg(created_after)::timestamptz IS NULL OR created_at >= sqlc.narg(created_after))
  AND (sqlc.narg(created_before)::timestamptz IS NULL OR created_at < sqlc.narg(created_before))
  AND (sqlc.narg(owner_id)::uuid IS NULL OR owner_id = sqlc.narg(owner_id))
  AND (sqlc.narg(in_space)::uuid IS NULL OR space_id = sqlc.narg(in_space))
  AND (sqlc.narg(under)::uuid IS NULL OR (id <> sqlc.narg(under) AND sqlc.narg(under) = ANY(item_path(id))))
  AND (CASE @sharing::text
    WHEN '' THEN true
    -- Given to the person or one of their groups, on the item or a folder above it, outside their own drive.
    WHEN 'with_me' THEN space_id <> @person_id::uuid AND EXISTS (SELECT 1 FROM shares sh WHERE sh.item_id = ANY(item_path(items.id))
      AND (sh.until IS NULL OR sh.until > @now::timestamptz)
      AND ((sh.kind = 'person' AND sh.principal_id = @person_id::uuid) OR (sh.kind = 'group' AND sh.principal_id = ANY(@group_ids::uuid[]))))
    -- In the person's own drive, given to someone (on it or a folder above it) or reachable by a link.
    WHEN 'by_me' THEN space_id = @person_id::uuid AND (
      EXISTS (SELECT 1 FROM shares sh WHERE sh.item_id = ANY(item_path(items.id)) AND (sh.until IS NULL OR sh.until > @now::timestamptz))
      OR EXISTS (SELECT 1 FROM links l WHERE l.item_id = items.id AND (l.expires_at IS NULL OR l.expires_at > @now::timestamptz)))
    -- not_shared: no share on it or above it, and no link.
    ELSE NOT EXISTS (SELECT 1 FROM shares sh WHERE sh.item_id = ANY(item_path(items.id)) AND (sh.until IS NULL OR sh.until > @now::timestamptz))
      AND NOT EXISTS (SELECT 1 FROM links l WHERE l.item_id = items.id AND (l.expires_at IS NULL OR l.expires_at > @now::timestamptz))
  END)
ORDER BY similarity(name_key, casefold(normalize(@q::text, NFKC))) DESC, modified_at DESC, id
LIMIT @n OFFSET @skip;

-- name: VersionsByKey :many
-- Contents of versions and previews in the order the store lists keys, from just after a key: to find contents
-- the store no longer has, and contents nothing refers to.
SELECT k::text AS object_key FROM (
  SELECT object_key AS k FROM versions WHERE object_key COLLATE "C" > @after::text
  UNION ALL
  SELECT object_key FROM previews WHERE object_key IS NOT NULL AND object_key COLLATE "C" > @after::text
) known ORDER BY k COLLATE "C" LIMIT @n;

-- name: UnknownKeys :many
-- Of these keys, those nothing in the database refers to.
SELECT k::text FROM unnest(@keys::text[]) k
WHERE NOT EXISTS (SELECT 1 FROM versions v WHERE v.object_key = k)
  AND NOT EXISTS (SELECT 1 FROM uploads u WHERE u.object_key = k)
  AND NOT EXISTS (SELECT 1 FROM previews p WHERE p.object_key = k)
  AND NOT EXISTS (SELECT 1 FROM object_trash o WHERE o.object_key = k);

-- name: KnownUploads :many
-- Of these multipart uploads in the store, those an upload in the database still owns.
SELECT storage_upload FROM uploads WHERE storage_upload = ANY(@ids::text[]);

-- name: CreateUpload :one
INSERT INTO uploads (id, owner_id, space_id, parent_id, item_id, name, size, mime, object_key, storage_upload, expires_at)
VALUES (@id, @owner_id, @space_id, sqlc.narg(parent_id), sqlc.narg(item_id), @name, @size, @mime, @object_key, @storage_upload, @expires_at)
RETURNING *;

-- name: GetUpload :one
SELECT * FROM uploads WHERE id = $1;

-- name: LockUpload :one
SELECT * FROM uploads WHERE id = $1 FOR UPDATE;

-- name: TouchUpload :exec
UPDATE uploads SET expires_at = @expires_at WHERE id = @id;

-- name: SavePart :exec
INSERT INTO upload_parts (upload_id, n, size, sha256, etag) VALUES (@upload_id, @n, @size, @sha256, @etag)
ON CONFLICT (upload_id, n) DO UPDATE SET size = excluded.size, sha256 = excluded.sha256, etag = excluded.etag;

-- name: Parts :many
SELECT * FROM upload_parts WHERE upload_id = $1 ORDER BY n;

-- name: DeleteUpload :exec
DELETE FROM uploads WHERE id = $1;

-- name: ExpiredUploads :many
SELECT * FROM uploads WHERE expires_at < $1 ORDER BY expires_at LIMIT $2;

-- name: UploadsOf :many
SELECT * FROM uploads WHERE owner_id = $1 ORDER BY created_at;

-- name: ReparentOrphans :exec
-- Items trashed on their own inside folders that are now deleted for good stay in the trash, at the top of the space.
UPDATE items SET parent_id = NULL WHERE parent_id = ANY(@ids::uuid[]) AND NOT (id = ANY(@ids::uuid[]));

-- name: Record :exec
INSERT INTO activity (actor_id, action, space_id, item_id, name, data) VALUES (@actor_id, @action, @space_id, @item_id, @name, @data);

-- name: Activity :many
SELECT * FROM activity WHERE item_id = @item_id AND (sqlc.narg(before)::bigint IS NULL OR id < sqlc.narg(before)::bigint) ORDER BY id DESC LIMIT @n;

-- name: LargestFiles :many
SELECT * FROM items WHERE space_id = @space_id AND kind = 'file' ORDER BY size DESC, id LIMIT @n;

-- name: StorageBreakdown :one
-- Current versions, older versions and the trash of one space.
SELECT
  coalesce(sum(v.size) FILTER (WHERE i.trashed_at IS NULL AND v.id = i.version_id), 0)::bigint AS current_bytes,
  coalesce(sum(v.size) FILTER (WHERE i.trashed_at IS NULL AND v.id <> i.version_id), 0)::bigint AS version_bytes,
  coalesce(sum(v.size) FILTER (WHERE i.trashed_at IS NOT NULL), 0)::bigint AS trash_bytes
FROM versions v JOIN items i ON i.id = v.item_id WHERE i.space_id = @space_id;

-- name: SpaceUsed :one
-- What a space's versions add up to, to correct its count if it ever drifts.
SELECT coalesce(sum(v.size), 0)::bigint FROM versions v JOIN items i ON i.id = v.item_id WHERE i.space_id = $1;

-- name: SetUsed :exec
UPDATE spaces SET used_bytes = @bytes WHERE id = @id;

-- name: SpaceReserved :one
SELECT coalesce(sum(size), 0)::bigint FROM uploads WHERE space_id = $1;

-- name: SetReserved :exec
UPDATE spaces SET reserved_bytes = @bytes WHERE id = @id;

-- name: AllSpaces :many
SELECT * FROM spaces ORDER BY id;

-- name: ItemNamed :one
SELECT * FROM items WHERE space_id = @space_id AND parent_id IS NOT DISTINCT FROM sqlc.narg(parent_id)::uuid
  AND name_key = casefold(normalize(@name::text, NFKC)) AND trashed_at IS NULL;

-- name: ItemNames :many
SELECT id, name FROM items WHERE id = ANY(@ids::uuid[]);

-- name: SpaceActivity :many
-- What happened lately in a space, newest first.
SELECT * FROM activity WHERE space_id = @space_id AND (sqlc.narg(before)::bigint IS NULL OR id < sqlc.narg(before)::bigint) ORDER BY id DESC LIMIT @n;

-- name: DeleteVersion :one
DELETE FROM versions WHERE id = @id AND item_id = @item_id RETURNING *;

-- name: OldVersions :many
-- Versions past their retention: older than the cut, or beyond the newest ones kept. Never a file's current version.
SELECT v.id, v.item_id FROM versions v JOIN items i ON i.id = v.item_id
WHERE v.id IS DISTINCT FROM i.version_id
  AND (v.created_at < @before OR (SELECT count(*) FROM versions w WHERE w.item_id = v.item_id AND w.n > v.n) >= @keep::int)
ORDER BY v.created_at LIMIT @n;

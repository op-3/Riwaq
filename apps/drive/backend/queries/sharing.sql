-- name: ShareRole :one
-- The highest role given on the item or a folder above it to the person or one of their groups, still running.
WITH RECURSIVE up AS (
  SELECT i.id, i.parent_id FROM items i WHERE i.id = @item_id::uuid
  UNION ALL
  SELECT p.id, p.parent_id FROM items p JOIN up ON p.id = up.parent_id
)
SELECT coalesce(max(s.role), 0)::smallint FROM shares s JOIN up ON s.item_id = up.id
WHERE ((s.kind = 'person' AND s.principal_id = @person_id::uuid) OR (s.kind = 'group' AND s.principal_id = ANY(@group_ids::uuid[])))
  AND (s.until IS NULL OR s.until > @now::timestamptz);

-- name: MemberRole :one
SELECT coalesce(max(role), 0)::smallint FROM members
WHERE space_id = @space_id AND ((kind = 'person' AND principal_id = @person_id::uuid) OR (kind = 'group' AND principal_id = ANY(@group_ids::uuid[])));

-- name: SharesOn :many
-- The roles given on each of these items (an item and the folders above it).
SELECT * FROM shares WHERE item_id = ANY(@ids::uuid[]) ORDER BY granted_at, principal_id;

-- name: PutShare :exec
INSERT INTO shares (item_id, kind, principal_id, role, until, granted_by) VALUES (@item_id, @kind, @principal_id, @role, sqlc.narg(until), @by)
ON CONFLICT (item_id, kind, principal_id) DO UPDATE SET role = EXCLUDED.role, until = EXCLUDED.until, granted_by = EXCLUDED.granted_by, granted_at = now();

-- name: DeleteShare :execrows
DELETE FROM shares WHERE item_id = @item_id AND kind = @kind AND principal_id = @principal_id;

-- name: SharedWith :many
-- Items given to the person or their groups, still running and not in the trash, outside their own My
-- Drive; newest first.
SELECT DISTINCT ON (i.id) i.*, s.granted_at AS shared_at, s.granted_by AS shared_by FROM shares s JOIN items i ON i.id = s.item_id
WHERE ((s.kind = 'person' AND s.principal_id = @person_id::uuid) OR (s.kind = 'group' AND s.principal_id = ANY(@group_ids::uuid[])))
  AND (s.until IS NULL OR s.until > @now::timestamptz) AND i.trashed_at IS NULL AND i.space_id <> @person_id::uuid
ORDER BY i.id, s.granted_at DESC;

-- name: SharedItems :many
-- Which of these items have a role given on them, or a link.
SELECT item_id FROM shares WHERE item_id = ANY(@ids::uuid[])
UNION SELECT item_id FROM links WHERE item_id = ANY(@ids::uuid[]);

-- name: CreateSharedDrive :one
INSERT INTO spaces (id, kind, name, description, quota_bytes, created_by) VALUES (@id, 'shared', @name, @description, sqlc.narg(quota_bytes), @by)
RETURNING *;

-- name: UpdateSharedDrive :one
UPDATE spaces SET name = @name, description = @description, quota_bytes = sqlc.narg(quota_bytes) WHERE id = @id AND kind = 'shared' RETURNING *;

-- name: DeleteSpace :exec
DELETE FROM spaces WHERE id = $1 AND kind = 'shared';

-- name: SpaceItems :one
SELECT count(*) FROM items WHERE space_id = $1;

-- name: SharedDrivesOf :many
-- The Shared Drives the person is a member of, directly or through a group, with their best role.
SELECT sp.*, max(m.role)::smallint AS role FROM spaces sp JOIN members m ON m.space_id = sp.id
WHERE sp.kind = 'shared' AND ((m.kind = 'person' AND m.principal_id = @person_id::uuid) OR (m.kind = 'group' AND m.principal_id = ANY(@group_ids::uuid[])))
GROUP BY sp.id ORDER BY sp.name, sp.id;

-- name: Members :many
SELECT * FROM members WHERE space_id = $1 ORDER BY role DESC, added_at, principal_id;

-- name: LockMembers :many
SELECT * FROM members WHERE space_id = $1 FOR UPDATE;

-- name: PutMember :exec
INSERT INTO members (space_id, kind, principal_id, role, added_by) VALUES (@space_id, @kind, @principal_id, @role, @by)
ON CONFLICT (space_id, kind, principal_id) DO UPDATE SET role = EXCLUDED.role;

-- name: DeleteMember :execrows
DELETE FROM members WHERE space_id = @space_id AND kind = @kind AND principal_id = @principal_id;

-- name: GetLink :one
SELECT * FROM links WHERE item_id = $1;

-- name: LinkByToken :one
SELECT * FROM links WHERE token_hash = $1;

-- name: PutLink :one
INSERT INTO links (item_id, token_hash, token_sealed, audience, download, password_hash, expires_at, created_by)
VALUES (@item_id, @token_hash, @token_sealed, @audience, @download, sqlc.narg(password_hash), sqlc.narg(expires_at), @by)
ON CONFLICT (item_id) DO UPDATE SET audience = EXCLUDED.audience, download = EXCLUDED.download,
  password_hash = EXCLUDED.password_hash, expires_at = EXCLUDED.expires_at, failures = 0, locked_until = NULL
RETURNING *;

-- name: DeleteLink :execrows
DELETE FROM links WHERE item_id = $1;

-- name: LinkFailed :one
UPDATE links SET failures = failures + 1,
  locked_until = CASE WHEN failures + 1 >= 10 THEN sqlc.arg(now)::timestamptz + interval '15 minutes' ELSE locked_until END
WHERE item_id = sqlc.arg(item_id) RETURNING *;

-- name: LinkOpened :exec
UPDATE links SET failures = 0, locked_until = NULL WHERE item_id = $1 AND (failures > 0 OR locked_until IS NOT NULL);

-- name: CreateRequest :one
INSERT INTO access_requests (id, item_id, requester_id, message) VALUES (@id, @item_id, @requester_id, @message)
ON CONFLICT (item_id, requester_id) WHERE state = 'pending' DO UPDATE SET message = EXCLUDED.message
RETURNING *;

-- name: GetRequest :one
SELECT * FROM access_requests WHERE id = $1;

-- name: LockRequest :one
SELECT * FROM access_requests WHERE id = $1 FOR UPDATE;

-- name: DecideRequest :one
UPDATE access_requests SET state = @state, decided_by = @by, decided_at = now(), role = sqlc.narg(role), until = sqlc.narg(until)
WHERE id = @id AND state = 'pending' RETURNING *;

-- name: PendingRequests :many
-- Requests still waiting, for the items given, newest first.
SELECT * FROM access_requests WHERE state = 'pending' AND item_id = ANY(@ids::uuid[]) ORDER BY created_at DESC LIMIT @n;

-- name: OpenRequests :many
-- Every request still waiting, newest first, for the caller to keep those it may decide.
SELECT r.* FROM access_requests r JOIN items i ON i.id = r.item_id WHERE r.state = 'pending' AND i.trashed_at IS NULL
ORDER BY r.created_at DESC LIMIT @n;

-- name: MoveSubtree :exec
-- Ownership given away: everything inside the item goes to the My Drive of the new owner with it, the item itself
-- to its top under a name free there.
WITH RECURSIVE down AS (
  SELECT r.id FROM items r WHERE r.id = sqlc.arg(root)::uuid
  UNION ALL
  SELECT c.id FROM items c JOIN down ON c.parent_id = down.id
)
UPDATE items SET space_id = sqlc.arg(space_id)::uuid, owner_id = sqlc.arg(owner_id)::uuid,
  parent_id = CASE WHEN items.id = sqlc.arg(root)::uuid THEN NULL ELSE items.parent_id END,
  name = CASE WHEN items.id = sqlc.arg(root)::uuid THEN sqlc.arg(name)::text ELSE items.name END
FROM down WHERE items.id = down.id;

-- name: SubtreeBytes :one
WITH RECURSIVE down AS (
  SELECT r.id FROM items r WHERE r.id = @root::uuid
  UNION ALL
  SELECT c.id FROM items c JOIN down ON c.parent_id = down.id
)
SELECT coalesce(sum(v.size), 0)::bigint FROM versions v JOIN down ON v.item_id = down.id;

-- name: UploadsUnder :one
-- Uploads on their way into the item or a folder inside it.
WITH RECURSIVE down AS (
  SELECT r.id FROM items r WHERE r.id = @root::uuid
  UNION ALL
  SELECT c.id FROM items c JOIN down ON c.parent_id = down.id
)
SELECT count(*) FROM uploads u JOIN down ON u.parent_id = down.id OR u.item_id = down.id;

-- name: RecentIn :many
-- Files of these spaces changed most recently.
SELECT * FROM items WHERE space_id = ANY(@space_ids::uuid[]) AND kind = 'file' AND trashed_at IS NULL ORDER BY modified_at DESC, id LIMIT @n;

-- name: ActivityIn :many
-- What happened lately in these spaces, newest first.
SELECT * FROM activity WHERE space_id = ANY(@space_ids::uuid[]) AND (sqlc.narg(before)::bigint IS NULL OR id < sqlc.narg(before)::bigint)
ORDER BY id DESC LIMIT @n;

-- name: SharedSpaces :many
-- The spaces holding items given to the person or their groups, for search.
SELECT DISTINCT i.space_id FROM shares s JOIN items i ON i.id = s.item_id
WHERE ((s.kind = 'person' AND s.principal_id = @person_id::uuid) OR (s.kind = 'group' AND s.principal_id = ANY(@group_ids::uuid[])))
  AND (s.until IS NULL OR s.until > @now::timestamptz);

-- name: CountMembers :one
SELECT count(*) FROM members WHERE space_id = $1;

-- name: Audit :exec
-- An event for the organization's audit log that is not a file's activity: Shared Drives and their members.
INSERT INTO audit_outbox (actor_id, action, space_id, name, data) VALUES (@actor_id, @action, @space_id, @name, @data);

-- name: AuditBatch :many
SELECT * FROM audit_outbox ORDER BY id LIMIT @n;

-- name: AuditSent :exec
DELETE FROM audit_outbox WHERE id = ANY(@ids::uuid[]);

-- name: AuditWaiting :one
SELECT count(*) AS n, coalesce(min(at), now())::timestamptz AS oldest FROM audit_outbox;

-- name: KeepInside :exec
INSERT INTO inside_only (item_id) VALUES ($1) ON CONFLICT DO NOTHING;

-- name: InsideOnly :one
SELECT EXISTS (SELECT 1 FROM inside_only WHERE item_id = $1);

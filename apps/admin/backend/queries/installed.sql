-- name: PutInstalled :exec
-- Written only when something differs, so a restart tells the other products nothing.
INSERT INTO apps (id, version, manifest, core, address) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (id) DO UPDATE SET version = excluded.version, manifest = excluded.manifest, core = excluded.core, address = excluded.address, updated_at = now()
WHERE (apps.version, apps.manifest, apps.core, apps.address) IS DISTINCT FROM (excluded.version, excluded.manifest, excluded.core, excluded.address);

-- name: SetInstalledVersion :execrows
-- The version a product runs, as the installed release names it. Written only when it differs.
UPDATE apps SET version = $2, updated_at = now() WHERE id = $1 AND version IS DISTINCT FROM $2;

-- name: RemoveInstalled :execrows
DELETE FROM apps WHERE id = $1 AND NOT core;

-- name: ListInstalled :many
SELECT sqlc.embed(a), (SELECT count(*) FROM app_people p WHERE p.app_id = a.id) AS people FROM apps a ORDER BY a.core, a.id;

-- name: GetInstalled :one
SELECT sqlc.embed(a), (SELECT count(*) FROM app_people p WHERE p.app_id = a.id) AS people FROM apps a WHERE a.id = $1;

-- name: LockInstalled :one
SELECT * FROM apps WHERE id = $1 FOR UPDATE;

-- name: SetInstalledState :exec
UPDATE apps SET state = $2, updated_at = now() WHERE id = $1;

-- name: AccessGroups :many
SELECT g.id, g.name, g.kind, x.allow,
  (SELECT count(*) FROM effective_group_members m JOIN users u ON u.id = m.user_id AND u.status IN ('active', 'invited') WHERE m.group_id = g.id) AS people
FROM app_access x JOIN groups g ON g.id = x.group_id
WHERE x.app_id = $1 ORDER BY (g.kind = 'everyone') DESC, lower(g.name), g.id;

-- name: AccessPersons :many
SELECT u.id, u.first_name, u.last_name, u.email, u.status, x.allow, x.until, (x.until IS NOT NULL AND x.until <= now())::boolean AS expired
FROM app_access x JOIN users u ON u.id = x.user_id
WHERE x.app_id = $1 AND u.status <> 'deleted' ORDER BY lower(u.first_name || ' ' || u.last_name), u.id;

-- name: GroupAccess :one
SELECT x.allow, g.name FROM app_access x JOIN groups g ON g.id = x.group_id WHERE x.app_id = $1 AND x.group_id = $2;

-- name: PersonAccess :one
SELECT x.allow, x.until FROM app_access x WHERE x.app_id = $1 AND x.user_id = $2;

-- name: PutGroupAccess :exec
INSERT INTO app_access (app_id, group_id, allow, updated_by) VALUES ($1, $2, $3, $4)
ON CONFLICT (app_id, user_id, group_id) DO UPDATE SET allow = excluded.allow, updated_by = excluded.updated_by, updated_at = now();

-- name: PutPersonAccess :exec
INSERT INTO app_access (app_id, user_id, allow, until, updated_by) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (app_id, user_id, group_id) DO UPDATE SET allow = excluded.allow, until = excluded.until, updated_by = excluded.updated_by, updated_at = now();

-- name: DeleteGroupAccess :execrows
DELETE FROM app_access WHERE app_id = $1 AND group_id = $2;

-- name: DeletePersonAccess :execrows
DELETE FROM app_access WHERE app_id = $1 AND user_id = $2;

-- name: AccessGroupName :one
SELECT name, kind FROM groups WHERE id = $1;

-- name: AccessPersonName :one
SELECT first_name, last_name, email, status FROM users WHERE id = $1 AND status <> 'deleted';

-- name: CanOpen :one
SELECT EXISTS (SELECT 1 FROM app_people p JOIN apps a ON a.id = p.app_id AND a.state = 'on' WHERE p.app_id = $1 AND p.user_id = $2);

-- name: PersonApps :many
-- Each installed app and what decides this person's access to it: their own setting, a group, or nothing.
SELECT a.id, a.state,
  EXISTS (SELECT 1 FROM app_people p WHERE p.app_id = a.id AND p.user_id = sqlc.arg(user_id)::uuid)::boolean AS allowed,
  coalesce((SELECT CASE WHEN x.allow THEN 'own' ELSE 'blocked' END FROM app_access x
    WHERE x.app_id = a.id AND x.user_id = sqlc.arg(user_id)::uuid AND (x.until IS NULL OR x.until > now())), '')::text AS own,
  (SELECT x.until FROM app_access x WHERE x.app_id = a.id AND x.user_id = sqlc.arg(user_id)::uuid AND x.until > now()) AS until
FROM apps a WHERE NOT a.core ORDER BY a.id;

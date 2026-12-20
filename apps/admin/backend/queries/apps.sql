-- name: ListApps :many
SELECT sqlc.embed(a), coalesce(g.name, '')::text AS group_name FROM connected_apps a LEFT JOIN groups g ON g.id = a.group_id ORDER BY lower(a.name);

-- name: GetApp :one
SELECT sqlc.embed(a), coalesce(g.name, '')::text AS group_name FROM connected_apps a LEFT JOIN groups g ON g.id = a.group_id WHERE a.id = $1;

-- name: LockApp :one
SELECT * FROM connected_apps WHERE id = $1 FOR UPDATE;

-- name: LockAppRules :exec
-- Rules are written into Keycloak for all apps at once, and groups are copied there by a worker: one at a time.
SELECT pg_advisory_xact_lock(7426190115);

-- name: ListAppRules :many
SELECT key, who, second_step FROM connected_apps ORDER BY id;

-- name: InsertApp :one
INSERT INTO connected_apps (key, name, kind, client_id, enabled, public, redirect_urls, token_minutes, keep_minutes, reply_url, name_id, certificate, encrypt, encrypt_with,
  sign_out_url, share_profile, share_department, share_groups, share_phone, who, group_id, second_step, secret_at, updated_by)
VALUES (@key, @name, @kind, @client_id, @enabled, @public, @redirect_urls, @token_minutes, @keep_minutes, @reply_url, @name_id, @certificate, @encrypt, @encrypt_with,
  @sign_out_url, @share_profile, @share_department, @share_groups, @share_phone, @who, @group_id, @second_step, @secret_at, @updated_by) RETURNING *;

-- name: UpdateApp :one
UPDATE connected_apps SET name = @name, kind = @kind, client_id = @client_id, enabled = @enabled, public = @public, redirect_urls = @redirect_urls, token_minutes = @token_minutes,
  keep_minutes = @keep_minutes, reply_url = @reply_url, name_id = @name_id, certificate = @certificate, encrypt = @encrypt, encrypt_with = @encrypt_with, sign_out_url = @sign_out_url,
  share_profile = @share_profile, share_department = @share_department, share_groups = @share_groups, share_phone = @share_phone, who = @who, group_id = @group_id,
  second_step = @second_step, secret_at = @secret_at, updated_by = @updated_by, updated_at = now() WHERE id = @id RETURNING *;

-- name: SetAppKeycloakID :exec
UPDATE connected_apps SET keycloak_id = @keycloak_id WHERE id = @id;

-- name: AppSecretReplaced :exec
UPDATE connected_apps SET secret_at = now(), updated_by = @updated_by, updated_at = now() WHERE id = @id;

-- name: DeleteApp :exec
DELETE FROM connected_apps WHERE id = $1;

-- name: AppsLimitedTo :many
SELECT keycloak_id FROM connected_apps WHERE who = 'group' AND group_id = $1 AND keycloak_id IS NOT NULL;

-- name: AppsUsingGroup :one
SELECT count(*) FROM connected_apps WHERE group_id = $1;

-- name: LockMirror :one
-- One worker at a time copies groups to Keycloak.
SELECT pg_try_advisory_xact_lock(7426190115);

-- name: GroupsToMirror :many
SELECT w.id, w.name, coalesce(m.keycloak_id, '')::text AS keycloak_id FROM groups_to_mirror w LEFT JOIN mirrored_groups m ON m.group_id = w.id
WHERE m.group_id IS NULL OR m.name <> w.name;

-- name: MirroredGroup :one
SELECT keycloak_id FROM mirrored_groups WHERE group_id = $1;

-- name: MirroredGroupsGone :many
SELECT m.group_id, m.keycloak_id FROM mirrored_groups m WHERE NOT EXISTS (SELECT 1 FROM groups_to_mirror w WHERE w.id = m.group_id);

-- name: PutMirroredGroup :exec
INSERT INTO mirrored_groups (group_id, keycloak_id, name) VALUES (@group_id, @keycloak_id, @name)
ON CONFLICT (group_id) DO UPDATE SET keycloak_id = @keycloak_id, name = @name;

-- name: DeleteMirroredGroup :exec
DELETE FROM mirrored_groups WHERE group_id = $1;

-- name: DeleteMirroredMembers :exec
DELETE FROM mirrored_members WHERE group_id = $1;

-- name: MembersToMirror :many
SELECT mg.group_id, mg.keycloak_id AS keycloak_group, u.id AS user_id, u.keycloak_id::text AS keycloak_user
FROM mirrored_groups mg JOIN effective_group_members e ON e.group_id = mg.group_id JOIN users u ON u.id = e.user_id
WHERE u.keycloak_id IS NOT NULL AND u.status <> 'deleted'
  AND NOT EXISTS (SELECT 1 FROM mirrored_members mm WHERE mm.group_id = mg.group_id AND mm.user_id = u.id)
LIMIT 200;

-- name: MembersToUnmirror :many
-- People who left the group, were removed, or whose account in Keycloak was replaced.
SELECT mm.group_id, mm.user_id, mm.keycloak_user, mg.keycloak_id AS keycloak_group
FROM mirrored_members mm JOIN mirrored_groups mg ON mg.group_id = mm.group_id
WHERE NOT EXISTS (SELECT 1 FROM effective_group_members e JOIN users u ON u.id = e.user_id
                  WHERE e.group_id = mm.group_id AND e.user_id = mm.user_id AND u.keycloak_id = mm.keycloak_user AND u.status <> 'deleted')
LIMIT 200;

-- name: PutMirroredMember :exec
INSERT INTO mirrored_members (group_id, user_id, keycloak_user) VALUES (@group_id, @user_id, @keycloak_user) ON CONFLICT (group_id, user_id) DO UPDATE SET keycloak_user = @keycloak_user;

-- name: DeleteMirroredMember :exec
DELETE FROM mirrored_members WHERE group_id = @group_id AND user_id = @user_id;

-- name: SyncDepartmentPeople :exec
-- Apps may be told the department by name, and Keycloak holds a copy of it for each person.
INSERT INTO identity_jobs (kind, user_id) SELECT 'sync_user', id FROM users WHERE department_id = $1 AND status <> 'deleted';

-- name: ListDirectories :many
SELECT sqlc.embed(d), (SELECT count(*) FROM users u WHERE u.directory_id = d.id AND u.status <> 'deleted') AS people FROM directories d ORDER BY lower(d.name);

-- name: GetDirectory :one
SELECT sqlc.embed(d), (SELECT count(*) FROM users u WHERE u.directory_id = d.id AND u.status <> 'deleted') AS people FROM directories d WHERE d.id = $1;

-- name: LockDirectory :one
SELECT * FROM directories WHERE id = $1 FOR UPDATE;

-- name: InsertDirectory :one
INSERT INTO directories (keycloak_id, name, kind, host, port, tls, starttls, base_dn, bind_dn, filter, enabled, sync_minutes, suspend_missing, use_departments, updated_by)
VALUES (@keycloak_id, @name, @kind, @host, @port, @tls, @starttls, @base_dn, @bind_dn, @filter, @enabled, @sync_minutes, @suspend_missing, @use_departments, @updated_by) RETURNING id;

-- name: UpdateDirectory :exec
UPDATE directories SET name = @name, host = @host, port = @port, tls = @tls, starttls = @starttls, base_dn = @base_dn, bind_dn = @bind_dn, filter = @filter, enabled = @enabled, sync_minutes = @sync_minutes,
  suspend_missing = @suspend_missing, use_departments = @use_departments, updated_by = @updated_by, confirm_missing = false, sync_at = now(), updated_at = now() WHERE id = @id;

-- name: DeleteDirectory :exec
DELETE FROM directories WHERE id = $1;

-- name: WantSync :exec
UPDATE directories SET sync_at = now(), confirm_missing = confirm_missing OR @confirm_missing::bool WHERE id = @id;

-- name: WantSyncSoon :exec
-- Someone signed in whom Admin does not know yet. Most likely they are new in a directory.
UPDATE directories SET sync_at = now() WHERE enabled AND (tried_at IS NULL OR tried_at < now() - interval '30 seconds');

-- name: NextDirectory :one
-- Taking the turn moves the next one, so that two workers never read the same directory.
UPDATE directories SET tried_at = now(), sync_at = now() + make_interval(mins => sync_minutes)
WHERE id = (SELECT d.id FROM directories d WHERE d.enabled AND d.sync_at <= now() ORDER BY d.sync_at LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING *;

-- name: DirectorySynced :exec
UPDATE directories SET synced_at = now(), skipped = @skipped, missing = @missing, seen_groups = @seen_groups, groups_refused = @groups_refused, confirm_missing = false WHERE id = @id;

-- name: DirectoryEnded :exec
UPDATE directories SET ended_at = now(), last_error = @last_error WHERE id = @id;

-- name: DirectoryPeople :many
SELECT * FROM users WHERE directory_id = $1 ORDER BY id FOR UPDATE;

-- name: InsertDirectoryUser :one
INSERT INTO users (id, email, first_name, last_name, job_title, phone, department_id, status, source, directory_id, directory_entry, keycloak_id)
VALUES (@id, @email, @first_name, @last_name, @job_title, @phone, @department_id, 'active', 'directory', @directory_id, @directory_entry, @keycloak_id) RETURNING *;

-- name: UpdateDirectoryUser :exec
UPDATE users SET email = @email, first_name = @first_name, last_name = @last_name, job_title = @job_title, phone = @phone, department_id = @department_id, keycloak_id = @keycloak_id, updated_at = now() WHERE id = @id;

-- name: LeaveDirectory :exec
UPDATE users SET status = 'suspended', status_reason = '', left_directory_at = now(), updated_at = now() WHERE id = $1;

-- name: ReturnToDirectory :exec
UPDATE users SET status = 'active', status_reason = '', left_directory_at = NULL, updated_at = now() WHERE id = $1;

-- name: DetachDirectory :many
-- People stay when a directory is disconnected. They need an invitation, because their password stayed behind.
UPDATE users SET source = 'local', directory_id = NULL, directory_entry = NULL, left_directory_at = NULL, keycloak_id = NULL, two_step = '{}', two_step_asked = DEFAULT, last_sign_in_at = NULL,
  status = CASE WHEN status = 'active' THEN 'invited' ELSE status END, updated_at = now() WHERE directory_id = $1 RETURNING id;

-- name: DepartmentNames :many
SELECT id, riwaq_fold(name_en)::text AS en, riwaq_fold(name_ar)::text AS ar, riwaq_fold(@asked::text)::text AS asked FROM departments;

-- name: EmailOwner :one
SELECT id FROM users WHERE email = $1;

-- name: DirectoryGroups :many
SELECT dn, dn_key, group_id FROM directory_groups WHERE directory_id = $1 ORDER BY dn_key, group_id;

-- name: ClearDirectoryGroups :exec
DELETE FROM directory_groups WHERE directory_id = $1;

-- name: AddDirectoryGroup :exec
INSERT INTO directory_groups (directory_id, dn, dn_key, group_id) VALUES (@directory_id, @dn, @dn_key, @group_id) ON CONFLICT DO NOTHING;

-- name: DirectoryMembers :many
SELECT group_id, user_id FROM group_members WHERE directory_id = $1 FOR UPDATE;

-- name: AddDirectoryMember :execrows
-- Someone who is already in the group, added by hand, stays as they are.
INSERT INTO group_members (group_id, user_id, role, directory_id) VALUES (@group_id, @user_id, 'member', @directory_id) ON CONFLICT (group_id, user_id) DO NOTHING;

-- name: RemoveDirectoryMember :exec
DELETE FROM group_members WHERE group_id = @group_id AND user_id = @user_id AND directory_id = @directory_id;

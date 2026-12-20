-- name: ListRoles :many
SELECT r.*, (SELECT count(*) FROM role_assignments ra WHERE ra.role_id = r.id AND (ra.ends_at IS NULL OR ra.ends_at > now())) AS assignments
FROM roles r ORDER BY r.key IS NULL, r.created_at, r.name;

-- name: GetRole :one
SELECT * FROM roles WHERE id = $1;

-- name: RolePermissions :many
SELECT area, action, scope FROM role_permissions WHERE role_id = $1 ORDER BY area, action;

-- name: InsertRole :one
INSERT INTO roles (name, require_fresh_signin, trusted_network_only) VALUES (@name, @require_fresh_signin, @trusted_network_only) RETURNING *;

-- name: UpdateRole :one
UPDATE roles SET name = @name, require_fresh_signin = @require_fresh_signin, trusted_network_only = @trusted_network_only WHERE id = @id RETURNING *;

-- name: ClearRolePermissions :exec
DELETE FROM role_permissions WHERE role_id = $1;

-- name: AddRolePermission :exec
INSERT INTO role_permissions (role_id, area, action, scope) VALUES (@role_id, @area, @action, @scope);

-- name: DeleteRole :exec
DELETE FROM roles WHERE id = $1;

-- name: ListAssignments :many
SELECT ra.id, ra.role_id, r.key AS role_key, r.name AS role_name, ra.user_id, ra.group_id, ra.department_id, ra.ends_at, ra.reason, ra.created_at, ra.last_used_at,
       coalesce(g.name, nullif(trim(u.first_name || ' ' || u.last_name), ''), u.email)::text AS holder, u.department_id AS holder_department, g.department_id AS group_department
FROM role_assignments ra JOIN roles r ON r.id = ra.role_id LEFT JOIN users u ON u.id = ra.user_id LEFT JOIN groups g ON g.id = ra.group_id
WHERE (sqlc.narg(role_id)::uuid IS NULL OR ra.role_id = sqlc.narg(role_id)) AND (sqlc.narg(user_id)::uuid IS NULL OR ra.user_id = sqlc.narg(user_id))
  AND (sqlc.narg(group_id)::uuid IS NULL OR ra.group_id = sqlc.narg(group_id))
ORDER BY ra.created_at, ra.id;

-- name: GetAssignment :one
SELECT * FROM role_assignments WHERE id = $1 FOR UPDATE;

-- name: InsertAssignment :one
INSERT INTO role_assignments (role_id, user_id, group_id, department_id, ends_at, reason, assigned_by)
VALUES (@role_id, @user_id, @group_id, @department_id, @ends_at, @reason, @assigned_by) RETURNING *;

-- name: DeleteAssignment :exec
DELETE FROM role_assignments WHERE id = $1;

-- name: TouchAssignments :exec
-- When a role last allowed something. Written at most once an hour for each assignment.
UPDATE role_assignments SET last_used_at = now() WHERE id = ANY(@ids::uuid[]) AND (last_used_at IS NULL OR last_used_at < now() - interval '1 hour');

-- name: PersonGroups :many
-- Every group a person belongs to. role is empty when membership comes from a rule or a nested group.
SELECT g.id, g.name, g.kind, g.department_id, coalesce(m.role, '')::text AS role
FROM effective_group_members e JOIN groups g ON g.id = e.group_id LEFT JOIN group_members m ON m.group_id = g.id AND m.user_id = e.user_id
WHERE e.user_id = $1 ORDER BY g.kind <> 'everyone', g.name, g.id;

-- name: PersonRoles :many
-- Roles held now, directly or through a group.
SELECT ra.id, r.id AS role_id, r.key AS role_key, r.name AS role_name, ra.department_id, ra.ends_at, ra.group_id, g.name AS group_name
FROM role_assignments ra JOIN roles r ON r.id = ra.role_id LEFT JOIN groups g ON g.id = ra.group_id
WHERE (ra.user_id = @user_id OR ra.group_id IN (SELECT m.group_id FROM effective_group_members m WHERE m.user_id = @user_id))
  AND (ra.ends_at IS NULL OR ra.ends_at > now())
ORDER BY r.key IS NULL, r.name, ra.id;

-- name: PermissionsOfRoles :many
SELECT role_id, area, action, scope FROM role_permissions WHERE role_id = ANY(@roles::uuid[]) ORDER BY area, action;

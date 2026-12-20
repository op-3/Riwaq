-- name: Grants :many
-- Every permission a person holds now, directly or through a group. Only active accounts have any.
SELECT ra.id AS assignment_id, r.id AS role_id, r.key, r.name AS role_name, r.require_fresh_signin, r.trusted_network_only,
       rp.area, rp.action, rp.scope, ra.department_id AS assigned_department, u.department_id AS own_department
FROM users u
JOIN role_assignments ra ON ra.user_id = u.id
  OR ra.group_id IN (SELECT m.group_id FROM effective_group_members m WHERE m.user_id = u.id)
JOIN roles r ON r.id = ra.role_id
JOIN role_permissions rp ON rp.role_id = r.id
WHERE u.id = $1 AND u.status = 'active' AND (ra.ends_at IS NULL OR ra.ends_at > now());

-- name: DepartmentTree :many
-- A department and everything below it.
WITH RECURSIVE tree AS (
  SELECT d.id FROM departments d WHERE d.id = ANY(@roots::uuid[])
  UNION
  SELECT c.id FROM departments c JOIN tree t ON c.parent_id = t.id
)
SELECT id FROM tree;

-- name: LockSuperAdmins :exec
-- Serializes every change that could remove the last super administrator.
SELECT pg_advisory_xact_lock(hashtext('riwaq.super_admin'));

-- name: CountSuperAdmins :one
SELECT count(DISTINCT u.id)
FROM roles r
JOIN role_assignments ra ON ra.role_id = r.id AND ra.department_id IS NULL AND ra.ends_at IS NULL
JOIN users u ON u.status = 'active'
  AND (u.id = ra.user_id OR u.id IN (SELECT m.user_id FROM effective_group_members m WHERE m.group_id = ra.group_id))
WHERE r.key = 'super_admin';

-- name: GroupPermissions :many
-- What somebody gains by joining these groups, including through the groups above them.
WITH RECURSIVE up AS (
  SELECT g.id, g.parent_id FROM groups g WHERE g.id = ANY(@groups::uuid[])
  UNION
  SELECT p.id, p.parent_id FROM groups p JOIN up ON up.parent_id = p.id
)
SELECT DISTINCT rp.area, rp.action, rp.scope, ra.department_id FROM up
JOIN role_assignments ra ON ra.group_id = up.id AND (ra.ends_at IS NULL OR ra.ends_at > now())
JOIN role_permissions rp ON rp.role_id = ra.role_id;

-- name: DepartmentGroups :many
-- Groups that people join by belonging to these departments.
SELECT id FROM groups WHERE kind = 'department' AND department_id = ANY(@departments::uuid[]);

-- name: PermissionsAbove :many
-- Permissions whose reach grows when something is placed under this department.
WITH RECURSIVE up AS (
  SELECT d.id, d.parent_id FROM departments d WHERE d.id = @department
  UNION
  SELECT p.id, p.parent_id FROM departments p JOIN up ON up.parent_id = p.id
)
SELECT DISTINCT rp.area, rp.action, rp.scope FROM role_assignments ra JOIN role_permissions rp ON rp.role_id = ra.role_id
WHERE (ra.ends_at IS NULL OR ra.ends_at > now())
  AND (ra.department_id IN (SELECT up.id FROM up)
    OR (rp.scope = 'department' AND EXISTS (SELECT 1 FROM users u WHERE u.department_id IN (SELECT up.id FROM up) AND u.status <> 'deleted'
        AND (u.id = ra.user_id OR EXISTS (SELECT 1 FROM effective_group_members m WHERE m.group_id = ra.group_id AND m.user_id = u.id)))));

-- name: GetOrganization :one
SELECT * FROM organization;

-- name: SaveOrganization :one
INSERT INTO organization (name_en, name_ar, legal_name, domain, support_email, default_lang, time_zone, quota_bytes)
VALUES (@name_en, @name_ar, @legal_name, @domain, @support_email, @default_lang, @time_zone, @quota_bytes)
ON CONFLICT (id) DO UPDATE SET name_en = @name_en, name_ar = @name_ar, legal_name = @legal_name, domain = @domain, support_email = @support_email,
  default_lang = @default_lang, time_zone = @time_zone, quota_bytes = @quota_bytes, updated_at = now()
RETURNING *;

-- name: ListDepartments :many
-- The whole tree. people counts everyone in the department and below it.
WITH RECURSIVE tree AS (
  SELECT d.id AS root, d.id FROM departments d
  UNION
  SELECT t.root, c.id FROM tree t JOIN departments c ON c.parent_id = t.id
), counts AS (
  SELECT t.root, count(u.id) AS people FROM tree t JOIN users u ON u.department_id = t.id AND u.status <> 'deleted' GROUP BY t.root
)
SELECT d.id, d.name_en, d.name_ar, d.parent_id, d.manager_id, d.quota_bytes, coalesce(nullif(trim(m.first_name || ' ' || m.last_name), ''), m.email, '')::text AS manager_name,
       coalesce(c.people, 0)::bigint AS people, (SELECT count(*) FROM departments k WHERE k.parent_id = d.id) AS children
FROM departments d LEFT JOIN users m ON m.id = d.manager_id LEFT JOIN counts c ON c.root = d.id
WHERE (@all_departments::bool OR d.id = ANY(@departments::uuid[]))
ORDER BY d.name_en, d.id;

-- name: GetDepartment :one
SELECT * FROM departments WHERE id = $1;

-- name: InsertDepartment :one
INSERT INTO departments (name_en, name_ar, parent_id, manager_id, quota_bytes) VALUES (@name_en, @name_ar, @parent_id, @manager_id, @quota_bytes) RETURNING *;

-- name: UpdateDepartment :one
UPDATE departments SET name_en = @name_en, name_ar = @name_ar, parent_id = @parent_id, manager_id = @manager_id, quota_bytes = @quota_bytes WHERE id = @id RETURNING *;

-- name: CountDepartmentPeople :one
SELECT count(*) FROM users WHERE department_id = $1 AND status <> 'deleted';

-- name: DeleteDepartment :exec
DELETE FROM departments WHERE id = $1;

-- name: ListGroups :many
WITH counts AS (SELECT group_id, count(*) AS people FROM effective_group_members GROUP BY group_id)
SELECT g.id, g.name, g.description, g.kind, g.department_id, g.parent_id, g.quota_bytes, g.can_request_more,
       coalesce(c.people, 0)::bigint AS people, count(*) OVER () AS total
FROM groups g LEFT JOIN counts c ON c.group_id = g.id
WHERE (@all_departments::bool OR g.department_id = ANY(@departments::uuid[]))
  AND (sqlc.narg(search)::text IS NULL OR g.search LIKE '%' || replace(replace(replace(riwaq_fold(sqlc.narg(search)), '\', '\\'), '%', '\%'), '_', '\_') || '%')
  AND (sqlc.narg(kind)::text IS NULL OR g.kind = sqlc.narg(kind))
ORDER BY g.kind <> 'everyone', g.name, g.id LIMIT @page_size OFFSET @skip;

-- name: LockGroup :one
SELECT * FROM groups WHERE id = $1 FOR UPDATE;

-- name: GetGroup :one
SELECT * FROM groups WHERE id = $1;

-- name: InsertGroup :one
INSERT INTO groups (name, description, kind, department_id, parent_id, quota_bytes, can_request_more)
VALUES (@name, @description, @kind, @department_id, @parent_id, @quota_bytes, @can_request_more) RETURNING *;

-- name: UpdateGroup :one
UPDATE groups SET name = @name, description = @description, kind = @kind, department_id = @department_id, parent_id = @parent_id,
  quota_bytes = @quota_bytes, can_request_more = @can_request_more WHERE id = @id RETURNING *;

-- name: DeleteGroup :exec
DELETE FROM groups WHERE id = $1;

-- name: GroupAncestors :many
WITH RECURSIVE up AS (
  SELECT g.id, g.parent_id FROM groups g WHERE g.id = $1
  UNION
  SELECT p.id, p.parent_id FROM groups p JOIN up ON up.parent_id = p.id
)
SELECT id FROM up;

-- name: ListMembers :many
-- role is empty for people who are members through a rule or a nested group.
SELECT u.id, u.first_name, u.last_name, u.email, u.job_title, u.photo_version, u.status, coalesce(gm.role, '')::text AS role, count(*) OVER () AS total
FROM effective_group_members m JOIN users u ON u.id = m.user_id LEFT JOIN group_members gm ON gm.group_id = m.group_id AND gm.user_id = u.id
WHERE m.group_id = @group_id
ORDER BY (gm.role = 'manager') DESC NULLS LAST, u.last_name, u.first_name, u.id LIMIT @page_size OFFSET @skip;

-- name: PutMember :exec
INSERT INTO group_members (group_id, user_id, role) VALUES (@group_id, @user_id, @role) ON CONFLICT (group_id, user_id) DO UPDATE SET role = @role;

-- name: DeleteMember :execrows
DELETE FROM group_members WHERE group_id = @group_id AND user_id = @user_id;

-- name: UsersByID :many
SELECT * FROM users WHERE id = ANY(@ids::uuid[]) AND status <> 'deleted';

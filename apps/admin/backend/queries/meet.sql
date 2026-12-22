-- name: AskWatch :one
INSERT INTO meet_watches (meeting_id, title, organizer, requested_by, requested_name, reason, minutes)
VALUES (@meeting_id, @title, @organizer, @requested_by, @requested_name, @reason, @minutes) RETURNING *;

-- name: ExpireWatches :many
-- A request nobody answered, or an approval nobody used, ends after 15 minutes; watching ends when its time is up.
UPDATE meet_watches SET state = CASE WHEN state = 'watching' THEN 'ended' ELSE 'cancelled' END,
  ended_at = CASE WHEN state = 'watching' THEN started_at + make_interval(mins => minutes) END
WHERE (state = 'requested' AND created_at < now() - interval '15 minutes')
   OR (state = 'approved' AND decided_at < now() - interval '15 minutes')
   OR (state = 'watching' AND started_at + make_interval(mins => minutes) < now())
RETURNING *;

-- name: Watches :many
SELECT * FROM meet_watches ORDER BY created_at DESC LIMIT 200;

-- name: GetWatch :one
SELECT * FROM meet_watches WHERE id = $1;

-- name: DecideWatch :one
UPDATE meet_watches SET state = @state, decided_by = @decided_by, decided_name = @decided_name, decision = @decision, decided_at = now()
WHERE id = @id AND state = 'requested' AND created_at >= now() - interval '15 minutes' AND requested_by <> @decided_by RETURNING *;

-- name: StartWatch :one
UPDATE meet_watches SET state = 'watching', started_at = now()
WHERE id = @id AND state = 'approved' AND requested_by = @requested_by AND decided_at >= now() - interval '15 minutes' RETURNING *;

-- name: EndWatch :one
UPDATE meet_watches SET state = CASE WHEN state = 'watching' THEN 'ended' ELSE 'cancelled' END, ended_at = now()
WHERE id = @id AND state IN ('requested','approved','watching') RETURNING *;

-- name: Watching :many
SELECT * FROM meet_watches WHERE state = 'watching';

-- name: Supervisors :many
-- Active people who may watch meetings now.
SELECT DISTINCT u.id, u.email, coalesce(nullif(trim(u.first_name || ' ' || u.last_name), ''), u.email)::text AS name,
  coalesce(u.lang, o.default_lang, 'en')::text AS lang, u.department_id, coalesce(d.name_en, '')::text AS department_en, coalesce(d.name_ar, '')::text AS department_ar
FROM users u LEFT JOIN organization o ON true
JOIN role_assignments ra ON ra.user_id = u.id
JOIN role_permissions rp ON rp.role_id = ra.role_id
LEFT JOIN departments d ON d.id = u.department_id
WHERE u.status = 'active' AND rp.area = 'meet_watch' AND (ra.ends_at IS NULL OR ra.ends_at > now())
ORDER BY name;

-- name: AllDepartmentNames :many
SELECT id, name_en, name_ar FROM departments;

-- name: ListUsers :many
-- total is counted in the same statement so that the page and the count agree.
SELECT u.id, u.email, u.first_name, u.last_name, u.job_title, u.status, u.source, u.quota_bytes, u.photo_version, u.last_sign_in_at, u.created_at,
       u.department_id, d.name_en AS department_en, d.name_ar AS department_ar,
       coalesce((SELECT array_agg(DISTINCT coalesce(r.key, r.name) ORDER BY coalesce(r.key, r.name)) FROM role_assignments ra JOIN roles r ON r.id = ra.role_id
                 WHERE ra.user_id = u.id AND (ra.ends_at IS NULL OR ra.ends_at > now())), '{}')::text[] AS roles,
       count(*) OVER () AS total
FROM users u LEFT JOIN departments d ON d.id = u.department_id
WHERE (u.status <> 'deleted' OR sqlc.narg(status) = 'deleted')
  AND (@all_departments::bool OR u.department_id = ANY(@departments::uuid[]))
  AND (sqlc.narg(search)::text IS NULL OR u.search LIKE '%' || replace(replace(replace(riwaq_fold(sqlc.narg(search)), '\', '\\'), '%', '\%'), '_', '\_') || '%')
  AND (sqlc.narg(department_id)::uuid IS NULL OR u.department_id = sqlc.narg(department_id))
  AND (sqlc.narg(status)::text IS NULL OR u.status = sqlc.narg(status))
  AND (sqlc.narg(role_id)::uuid IS NULL OR EXISTS (SELECT 1 FROM role_assignments x WHERE x.user_id = u.id AND x.role_id = sqlc.narg(role_id)))
ORDER BY u.last_name, u.first_name, u.id
LIMIT @page_size OFFSET @skip;

-- name: GetUser :one
SELECT sqlc.embed(u), d.name_en AS department_en, d.name_ar AS department_ar FROM users u LEFT JOIN departments d ON d.id = u.department_id WHERE u.id = $1;

-- name: LockUser :one
SELECT * FROM users WHERE id = $1 FOR UPDATE;

-- name: InsertUser :one
INSERT INTO users (email, first_name, last_name, job_title, department_id, status, lang, quota_bytes)
VALUES (@email, @first_name, @last_name, @job_title, @department_id, @status, @lang, @quota_bytes) RETURNING *;

-- name: UpdateUser :one
UPDATE users SET email = @email, first_name = @first_name, last_name = @last_name, job_title = @job_title, department_id = @department_id,
  lang = @lang, quota_bytes = @quota_bytes, updated_at = now() WHERE id = @id RETURNING *;

-- name: SetUserStatus :exec
UPDATE users SET status = @status, status_reason = @reason, updated_at = now(),
  deleted_at = CASE WHEN @status::text = 'deleted' THEN now() END WHERE id = @id;

-- name: SetKeycloakID :exec
UPDATE users SET keycloak_id = @keycloak_id WHERE id = @id AND keycloak_id IS DISTINCT FROM @keycloak_id;

-- name: SignedIn :exec
-- The first sign-in completes an invitation. Writes only once per sign-in.
UPDATE users SET last_sign_in_at = @at::timestamptz, status = 'active'
WHERE id = @id AND status IN ('active','invited') AND (last_sign_in_at IS NULL OR last_sign_in_at < @at);

-- name: InsertOwner :one
INSERT INTO users (id, email, first_name, last_name, status, lang) VALUES (@id, @email, @first_name, @last_name, 'active', @lang) RETURNING *;

-- name: AssignSuperAdmin :exec
INSERT INTO role_assignments (role_id, user_id, reason) SELECT r.id, @user_id, 'First administrator' FROM roles r WHERE r.key = 'super_admin';

-- name: AddIdentityJob :exec
INSERT INTO identity_jobs (kind, user_id) VALUES (@kind, @user_id);

-- name: DueIdentityJobs :many
-- Only the oldest open job of each person, so their changes are applied in order. An email that cannot be
-- sent never holds up a suspension.
SELECT * FROM identity_jobs j
WHERE j.done_at IS NULL AND j.run_after <= now()
  AND NOT EXISTS (SELECT 1 FROM identity_jobs e WHERE e.user_id = j.user_id AND e.done_at IS NULL AND e.id < j.id AND e.kind <> 'send_invitation')
ORDER BY j.id LIMIT 20 FOR UPDATE SKIP LOCKED;

-- name: FinishIdentityJob :exec
UPDATE identity_jobs SET done_at = now(), last_error = '' WHERE id = $1;

-- name: RetryIdentityJob :exec
UPDATE identity_jobs SET attempts = attempts + 1, last_error = @last_error, run_after = now() + make_interval(secs => least(600, power(2, least(attempts, 10))::int)) WHERE id = @id;

-- name: PendingIdentity :many
SELECT kind, attempts, last_error, created_at FROM identity_jobs WHERE user_id = $1 AND done_at IS NULL AND kind <> 'send_invitation' ORDER BY id;

-- name: UserPermissions :many
-- What a person's roles contain. Used to stop a lesser administrator from acting on a stronger one.
SELECT DISTINCT rp.area, rp.action, rp.scope, ra.department_id FROM role_assignments ra JOIN role_permissions rp ON rp.role_id = ra.role_id
WHERE (ra.ends_at IS NULL OR ra.ends_at > now())
  AND (ra.user_id = @user_id::uuid OR ra.group_id IN (SELECT m.group_id FROM effective_group_members m WHERE m.user_id = @user_id));

-- name: ManagedGroups :many
SELECT g.id, g.name FROM groups g JOIN group_members m ON m.group_id = g.id AND m.user_id = $1 AND m.role = 'manager'
WHERE NOT EXISTS (SELECT 1 FROM group_members o JOIN users u ON u.id = o.user_id AND u.status = 'active' WHERE o.group_id = g.id AND o.role = 'manager' AND o.user_id <> $1);

-- name: AddInvitation :exec
INSERT INTO invitations (user_id, invited_by, expires_at) VALUES (@user_id, @invited_by, now() + make_interval(days => @days::int));

-- name: LatestInvitation :one
SELECT id, expires_at, sent_at, created_at FROM invitations WHERE user_id = $1 ORDER BY created_at DESC, id DESC LIMIT 1;

-- name: InvitationSent :exec
-- The link lives for a rounded time counted from now, so the recorded end follows it.
UPDATE invitations SET sent_at = now(), expires_at = now() + make_interval(secs => @seconds::int) WHERE id = @id;

-- name: InvitationProblem :one
-- Whether the last attempt to send failed. The text can name internal addresses, so it is not returned.
SELECT EXISTS (SELECT 1 FROM identity_jobs WHERE user_id = $1 AND kind = 'send_invitation' AND done_at IS NULL AND last_error <> '');

-- name: DropInvitations :exec
DELETE FROM invitations WHERE user_id = $1;

-- name: EmailsInUse :many
SELECT email FROM users WHERE email = ANY(@emails::text[]);

-- name: PersonSignedIn :one
-- For sign-ins to any app, read from Keycloak's events. The result says whether the name is still missing.
UPDATE users SET last_sign_in_at = greatest(last_sign_in_at, @at::timestamptz), status = CASE status WHEN 'invited' THEN 'active' ELSE status END
WHERE keycloak_id = @keycloak_id::text AND status IN ('active','invited') AND (last_sign_in_at IS NULL OR last_sign_in_at < @at OR first_name = '')
RETURNING id, (first_name = '' AND last_name = '')::boolean AS unnamed;

-- name: NamePerson :exec
UPDATE users SET first_name = @first_name, last_name = @last_name WHERE id = @id AND first_name = '' AND last_name = '';

-- name: MatchDepartments :many
-- Departments by name in either language, as a person would type it in a file.
SELECT n.name::text AS name, d.id FROM unnest(@names::text[]) AS n(name)
JOIN departments d ON riwaq_fold(d.name_en) = riwaq_fold(n.name) OR riwaq_fold(d.name_ar) = riwaq_fold(n.name)
GROUP BY n.name, d.id;

-- name: PurgeDeletedUsers :many
-- People deleted more than @days days ago. One whose account in the sign-in service is still waiting to be removed stays until that is done.
DELETE FROM users u WHERE u.status = 'deleted' AND u.deleted_at < now() - make_interval(days => @days::int)
  AND NOT EXISTS (SELECT 1 FROM identity_jobs j WHERE j.user_id = u.id AND j.done_at IS NULL)
RETURNING u.id, u.first_name, u.last_name;

-- name: ReconcileUsers :many
-- Everyone Riwaq knows, and whether a change of theirs is still on its way to the sign-in service.
SELECT u.id, u.email, u.first_name, u.last_name, u.status, u.source, u.keycloak_id,
       EXISTS (SELECT 1 FROM identity_jobs j WHERE j.user_id = u.id AND j.done_at IS NULL) AS busy
FROM users u;

-- name: AccountOwner :many
-- The people a Keycloak account could belong to: by the ID Riwaq stored, or by the mark on the account.
SELECT u.id, u.keycloak_id FROM users u WHERE u.keycloak_id = @keycloak_id::text OR u.id::text = @riwaq_id::text;

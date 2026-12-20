-- name: FeedPage :many
-- Stops before the oldest transaction that is still running, so a slow commit is never skipped.
SELECT seq, entity, id FROM directory_changes
WHERE seq > @after AND tx < pg_snapshot_xmin(pg_current_snapshot()) ORDER BY seq LIMIT @n;

-- name: FeedReader :one
SELECT id FROM apps WHERE feed_token_hash = $1;

-- name: SetFeedToken :execrows
-- Admin owns the directory and the sign-in service is given it by Admin; every other product, Portal too, reads it.
UPDATE apps SET feed_token_hash = $2 WHERE id = $1 AND id NOT IN ('admin', 'sso');

-- name: CompactFeed :execrows
-- An entry says "look at this thing again", so only the newest one about a thing is needed.
DELETE FROM directory_changes d USING directory_changes n
WHERE n.entity = d.entity AND n.id = d.id AND n.seq > d.seq AND n.tx < pg_snapshot_xmin(pg_current_snapshot());

-- name: FeedUsers :many
-- Someone who was deleted is passed on as that and nothing more.
SELECT u.id::text AS id, (CASE WHEN u.status = 'deleted' THEN jsonb_build_object('id', u.id, 'status', u.status)
  ELSE jsonb_build_object('id', u.id, 'email', u.email, 'firstName', u.first_name, 'lastName', u.last_name, 'jobTitle', u.job_title, 'status', u.status,
    'departmentId', u.department_id, 'lang', u.lang, 'quotaBytes', u.quota_bytes, 'photoVersion', u.photo_version) END)::jsonb AS data
FROM users u WHERE u.id = ANY(@ids::uuid[]);

-- name: FeedGroups :many
SELECT g.id::text AS id, jsonb_build_object('id', g.id, 'name', g.name, 'kind', g.kind, 'parentId', g.parent_id, 'departmentId', g.department_id, 'quotaBytes', g.quota_bytes)::jsonb AS data
FROM groups g WHERE g.id = ANY(@ids::uuid[]);

-- name: FeedMemberships :many
-- The people chosen by hand. Who else counts follows from the group's kind and from the groups inside it.
SELECT g.id::text AS id, jsonb_build_object('groupId', g.id, 'members', coalesce((
  SELECT jsonb_agg(jsonb_build_object('userId', m.user_id, 'role', m.role) ORDER BY m.user_id) FROM group_members m WHERE m.group_id = g.id), '[]'::jsonb))::jsonb AS data
FROM groups g WHERE g.id = ANY(@ids::uuid[]);

-- name: FeedDepartments :many
SELECT d.id::text AS id, jsonb_build_object('id', d.id, 'nameEn', d.name_en, 'nameAr', d.name_ar, 'parentId', d.parent_id, 'managerId', d.manager_id, 'quotaBytes', d.quota_bytes)::jsonb AS data
FROM departments d WHERE d.id = ANY(@ids::uuid[]);

-- name: FeedApps :many
SELECT a.id, jsonb_build_object('id', a.id, 'version', a.version, 'state', a.state, 'core', a.core, 'url', coalesce(a.manifest ->> 'url', ''), 'address', a.address)::jsonb AS data
FROM apps a WHERE a.id = ANY(@ids::text[]);

-- name: FeedAccess :many
SELECT a.id, jsonb_build_object('appId', a.id,
  'groups', coalesce((SELECT jsonb_agg(jsonb_build_object('groupId', x.group_id, 'allow', x.allow) ORDER BY x.group_id) FROM app_access x WHERE x.app_id = a.id AND x.group_id IS NOT NULL), '[]'::jsonb),
  'people', coalesce((SELECT jsonb_agg(jsonb_build_object('userId', x.user_id, 'allow', x.allow, 'until', x.until) ORDER BY x.user_id) FROM app_access x WHERE x.app_id = a.id AND x.user_id IS NOT NULL), '[]'::jsonb))::jsonb AS data
FROM apps a WHERE a.id = ANY(@ids::text[]);

-- name: FeedOrganization :many
-- Drive's rules travel with the organization.
SELECT 'true'::text AS id, jsonb_build_object('nameEn', o.name_en, 'nameAr', o.name_ar, 'defaultLang', o.default_lang, 'timeZone', o.time_zone, 'quotaBytes', o.quota_bytes,
  'driveOutsideLinks', d.outside_links, 'driveLinkDays', d.link_days, 'driveLinkPassword', d.link_password, 'driveLinkDownload', d.link_download,
  'driveMaxFileBytes', d.max_file_bytes, 'driveBlockedExtensions', to_jsonb(d.blocked_extensions), 'driveTrashDays', d.trash_days,
  'driveVersionsKept', d.versions_kept, 'driveVersionDays', d.version_days, 'driveScan', d.scan)::jsonb AS data
FROM organization o CROSS JOIN drive_policy d;

-- name: AppAudit :execrows
-- An event a product reports for the audit log. The person's name is the directory's at the time it arrives.
INSERT INTO audit_events (id, at, app, actor_id, actor_name, action, resource_type, resource_id, resource_name, outcome, context)
SELECT @id::uuid, least(@at::timestamptz, now()), @app::text, sqlc.narg(actor_id)::uuid,
  coalesce((SELECT trim(u.first_name || ' ' || u.last_name) FROM users u WHERE u.id = sqlc.narg(actor_id)::uuid), ''),
  @action::text, @resource_type::text, @resource_id::text, @resource_name::text, 'ok', @context::jsonb
ON CONFLICT (id) DO NOTHING;

-- name: InsertAudit :exec
INSERT INTO audit_events (app, actor_id, actor_name, action, resource_type, resource_id, resource_name, outcome, ip, request_id, before, after, context)
VALUES (@app, @actor_id, @actor_name, @action, @resource_type, @resource_id, @resource_name, @outcome, @ip, @request_id, @before, @after, @context);

-- name: ListAudit :many
SELECT e.* FROM audit_events e
WHERE (@all_departments::bool OR EXISTS (SELECT 1 FROM users u WHERE u.id = e.actor_id AND u.department_id = ANY(@departments::uuid[])))
  AND (sqlc.narg(before_at)::timestamptz IS NULL OR (e.at, e.id) < (sqlc.narg(before_at), sqlc.narg(before_id)::uuid))
  AND (sqlc.narg(actor_id)::uuid IS NULL OR e.actor_id = sqlc.narg(actor_id))
  AND (sqlc.narg(action)::text IS NULL OR e.action = sqlc.narg(action))
  AND (sqlc.narg(actions)::text[] IS NULL OR e.action = ANY(sqlc.narg(actions)::text[]))
  AND (sqlc.narg(app)::text IS NULL OR e.app = sqlc.narg(app) OR starts_with(e.action, sqlc.narg(app) || '.'))
  AND (sqlc.narg(outcome)::text IS NULL OR e.outcome = sqlc.narg(outcome))
  AND (sqlc.narg(resource_type)::text IS NULL OR e.resource_type = sqlc.narg(resource_type))
  AND (sqlc.narg(resource_id)::text IS NULL OR e.resource_id = sqlc.narg(resource_id))
  AND (sqlc.narg(search)::text IS NULL OR strpos(riwaq_fold(e.actor_name || ' ' || e.resource_name), riwaq_fold(sqlc.narg(search))) > 0)
  AND (sqlc.narg(since)::timestamptz IS NULL OR e.at >= sqlc.narg(since))
  AND (sqlc.narg(until)::timestamptz IS NULL OR e.at < sqlc.narg(until))
ORDER BY e.at DESC, e.id DESC LIMIT @page_size;

-- name: CountAudit :one
-- Counts up to @most records that match, so an export can be refused before it starts.
SELECT count(*) FROM (SELECT 1 FROM audit_events e
WHERE (@all_departments::bool OR EXISTS (SELECT 1 FROM users u WHERE u.id = e.actor_id AND u.department_id = ANY(@departments::uuid[])))
  AND (sqlc.narg(actor_id)::uuid IS NULL OR e.actor_id = sqlc.narg(actor_id))
  AND (sqlc.narg(action)::text IS NULL OR e.action = sqlc.narg(action))
  AND (sqlc.narg(actions)::text[] IS NULL OR e.action = ANY(sqlc.narg(actions)::text[]))
  AND (sqlc.narg(app)::text IS NULL OR e.app = sqlc.narg(app) OR starts_with(e.action, sqlc.narg(app) || '.'))
  AND (sqlc.narg(outcome)::text IS NULL OR e.outcome = sqlc.narg(outcome))
  AND (sqlc.narg(resource_type)::text IS NULL OR e.resource_type = sqlc.narg(resource_type))
  AND (sqlc.narg(resource_id)::text IS NULL OR e.resource_id = sqlc.narg(resource_id))
  AND (sqlc.narg(search)::text IS NULL OR strpos(riwaq_fold(e.actor_name || ' ' || e.resource_name), riwaq_fold(sqlc.narg(search))) > 0)
  AND (sqlc.narg(since)::timestamptz IS NULL OR e.at >= sqlc.narg(since))
  AND (sqlc.narg(until)::timestamptz IS NULL OR e.at < sqlc.narg(until))
LIMIT @most) x;

-- name: PurgeAudit :one
SELECT purge_audit(make_interval(days => @days::int))::bigint;


-- name: AuditOfOperation :one
-- Whether the log holds the request for an Agent operation, or a reconciliation of it.
SELECT EXISTS (SELECT 1 FROM audit_events WHERE action = ANY(@actions::text[]) AND context->>'operation' = @operation::text);

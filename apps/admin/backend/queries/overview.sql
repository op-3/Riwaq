-- name: SignedInByDay :many
-- People who signed in on each of the last seven days, where the organization is. Oldest day first.
SELECT d.day::date::text AS day,
  (SELECT count(DISTINCT e.user_id) FROM signin_events e WHERE e.result = 'ok' AND (e.at AT TIME ZONE tz.z)::date = d.day::date)::int AS people
FROM (SELECT coalesce((SELECT time_zone FROM organization), 'UTC') AS z) tz,
  LATERAL generate_series((now() AT TIME ZONE tz.z)::date - 6, (now() AT TIME ZONE tz.z)::date, interval '1 day') AS d(day)
ORDER BY d.day;

-- name: PeopleCounts :one
SELECT count(*) FILTER (WHERE status = 'active')::int AS active, count(*) FILTER (WHERE status = 'invited')::int AS invited,
  count(*) FILTER (WHERE status = 'suspended')::int AS suspended
FROM users;

-- name: FailedSignIns :one
-- Wrong passwords and locked accounts in the last 24 hours.
SELECT count(*)::int AS failed, count(DISTINCT user_id)::int AS accounts
FROM signin_events WHERE signin_events.at >= now() - interval '24 hours' AND result IN ('wrong', 'locked');

-- name: RecentAudit :many
SELECT id, at, actor_name, action, resource_name, outcome FROM audit_events WHERE action <> 'access.denied' ORDER BY at DESC, id DESC LIMIT 5;

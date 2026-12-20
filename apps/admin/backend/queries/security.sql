-- name: ListNetworks :many
SELECT n.id, n.kind, n.name, n.cidr::text AS cidr, n.enabled, n.added_at,
  coalesce(nullif(trim(u.first_name || ' ' || u.last_name), ''), u.email, '')::text AS added_by
FROM networks n LEFT JOIN users u ON u.id = n.added_by ORDER BY n.kind DESC, n.added_at, n.id;

-- name: NetworksOfKind :many
-- Only what is in force.
SELECT cidr::text FROM networks WHERE kind = $1 AND enabled;

-- name: GetNetwork :one
SELECT id, kind, name, cidr::text AS cidr, enabled FROM networks WHERE id = $1 FOR UPDATE;

-- name: InsertNetwork :one
INSERT INTO networks (kind, name, cidr, added_by) VALUES (@kind, @name, cidr(@cidr::text), @added_by) RETURNING id;

-- name: SetNetworkEnabled :exec
UPDATE networks SET enabled = $2 WHERE id = $1;

-- name: DeleteNetwork :exec
DELETE FROM networks WHERE id = $1;

-- name: CountNetworks :one
SELECT count(*) FROM networks;

-- name: RolesNeedingNetwork :one
-- Whether any role works only on a trusted network.
SELECT EXISTS (SELECT 1 FROM roles WHERE trusted_network_only);

-- name: ActorNeedsNetwork :one
-- Whether one of this person's roles works only on a trusted network.
SELECT EXISTS (
  SELECT 1 FROM role_assignments ra JOIN roles r ON r.id = ra.role_id AND r.trusted_network_only
  WHERE (ra.ends_at IS NULL OR ra.ends_at > now())
    AND (ra.user_id = $1 OR ra.group_id IN (SELECT m.group_id FROM effective_group_members m WHERE m.user_id = $1)));

-- name: SecurityFigures :one
SELECT
  (SELECT count(DISTINCT u.id) FROM roles r
     JOIN role_assignments ra ON ra.role_id = r.id AND ra.department_id IS NULL AND ra.ends_at IS NULL
     JOIN users u ON u.status = 'active' AND (u.id = ra.user_id OR u.id IN (SELECT m.user_id FROM effective_group_members m WHERE m.group_id = ra.group_id))
   WHERE r.key = 'super_admin')::bigint AS super_admins,
  (SELECT count(*) FROM audit_events e WHERE e.outcome = 'denied' AND e.at >= now() - interval '24 hours')::bigint AS refused,
  (SELECT count(*) FROM signin_events s WHERE s.result IN ('wrong', 'locked') AND s.at >= now() - interval '24 hours')::bigint AS failed_sign_ins,
  (SELECT count(*) FROM networks n WHERE n.kind = 'blocked')::bigint AS blocked_addresses,
  EXISTS (SELECT 1 FROM access_reviews ar WHERE ar.finished_at IS NULL)::bool AS review_open,
  EXISTS (SELECT 1 FROM access_reviews ar WHERE ar.finished_at >= now() - interval '180 days')::bool AS reviewed_lately,
  (SELECT count(*) FROM users u WHERE u.status = 'active')::bigint AS people,
  (SELECT count(*) FROM users u WHERE u.status = 'active' AND u.two_step && ARRAY['otp','webauthn'])::bigint AS with_two_step;

-- name: GrowOpenAlerts :exec
-- An open alert counts every failed attempt since it began.
UPDATE security_alerts a SET count = s.n, last_at = s.last_at, locked = s.locked, ip = s.ip, level = CASE WHEN s.locked THEN 'high' ELSE 'medium' END
FROM (SELECT o.id, count(*)::int AS n, max(e.at) AS last_at, bool_or(e.result = 'locked') AS locked, (array_agg(e.ip ORDER BY e.at DESC))[1] AS ip
      FROM security_alerts o JOIN signin_events e ON e.user_id = o.user_id AND e.at >= o.first_at AND e.result IN ('wrong', 'locked')
      WHERE o.closed_at IS NULL AND o.kind = 'failed_signins' GROUP BY o.id) s
WHERE a.id = s.id AND (a.count, a.last_at, a.locked) IS DISTINCT FROM (s.n, s.last_at, s.locked);

-- name: RaiseSignInAlerts :execrows
-- An account with @least failed attempts within an hour gets an alert, unless one is open. Attempts from before the
-- last alert was closed do not count again.
INSERT INTO security_alerts (kind, level, user_id, ip, count, locked, first_at, last_at)
SELECT 'failed_signins', CASE WHEN bool_or(e.result = 'locked') THEN 'high' ELSE 'medium' END, e.user_id,
       (array_agg(e.ip ORDER BY e.at DESC))[1], count(*)::int, bool_or(e.result = 'locked'), min(e.at), max(e.at)
FROM signin_events e
WHERE e.user_id IS NOT NULL AND e.result IN ('wrong', 'locked') AND e.at >= now() - interval '1 hour'
  AND e.at > coalesce((SELECT max(c.closed_at) FROM security_alerts c WHERE c.kind = 'failed_signins' AND c.user_id = e.user_id), '-infinity')
GROUP BY e.user_id HAVING count(*) >= @least::int
ON CONFLICT DO NOTHING;

-- name: ListAlerts :many
SELECT a.id, a.kind, a.level, a.user_id, a.ip, a.count, a.locked, a.first_at, a.last_at, a.closed_at,
  coalesce(nullif(trim(u.first_name || ' ' || u.last_name), ''), u.email)::text AS person, u.email, u.status AS person_status,
  coalesce(d.name_en, '')::text AS department_en, coalesce(d.name_ar, '')::text AS department_ar,
  coalesce(nullif(trim(c.first_name || ' ' || c.last_name), ''), '')::text AS closed_by_name
FROM security_alerts a JOIN users u ON u.id = a.user_id LEFT JOIN departments d ON d.id = u.department_id LEFT JOIN users c ON c.id = a.closed_by
WHERE (a.closed_at IS NOT NULL) = sqlc.arg(closed)::bool AND (sqlc.narg(id)::uuid IS NULL OR a.id = sqlc.narg(id))
ORDER BY a.last_at DESC, a.id LIMIT 200;

-- name: CountOpenAlerts :one
SELECT count(*) FROM security_alerts WHERE closed_at IS NULL;

-- name: AlertEvents :many
-- What happened during an alert, oldest first.
SELECT e.at, e.result, e.ip, e.app FROM signin_events e
WHERE e.user_id = @user_id AND e.at >= @first_at AND e.at - interval '10 minutes' <= @last_at
ORDER BY e.at, e.id LIMIT 200;

-- name: AddressSeenBefore :one
-- Whether this person signed in from the address before the alert began.
SELECT EXISTS (SELECT 1 FROM signin_events e WHERE e.user_id = @user_id AND e.ip = @ip AND e.result = 'ok' AND e.at < @before::timestamptz);

-- name: CloseAlert :one
UPDATE security_alerts SET closed_at = now(), closed_by = @closed_by WHERE id = @id AND closed_at IS NULL RETURNING user_id, count;

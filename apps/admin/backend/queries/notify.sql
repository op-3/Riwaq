-- name: NotifyAlerts :many
-- One notification when an account gets an alert, and one when the sign-in service locks it. An alert that begins
-- locked gets only the second. The unique key makes this safe to run as often as alerts are checked.
INSERT INTO notifications (topic, kind, ref, data, shown)
SELECT 'security', CASE WHEN a.locked THEN 'account_locked' ELSE 'failed_signins' END, a.id::text,
       jsonb_build_object('alertId', a.id, 'count', a.count, 'person', coalesce(nullif(trim(u.first_name || ' ' || u.last_name), ''), u.email)), @shown::bool
FROM security_alerts a JOIN users u ON u.id = a.user_id
WHERE a.closed_at IS NULL
ON CONFLICT (kind, ref) DO NOTHING
RETURNING *;

-- name: WhoMaySee :many
-- Active people who may view an area for the whole organization, directly or through a group: the same rule as Grants.
SELECT DISTINCT u.id, u.email, coalesce(u.lang, o.default_lang)::text AS lang
FROM users u CROSS JOIN organization o
JOIN role_assignments ra ON ra.user_id = u.id OR ra.group_id IN (SELECT m.group_id FROM effective_group_members m WHERE m.user_id = u.id)
JOIN role_permissions rp ON rp.role_id = ra.role_id
WHERE u.status = 'active' AND rp.area = @area AND rp.action = 'view' AND rp.scope = 'all'
  AND ra.department_id IS NULL AND (ra.ends_at IS NULL OR ra.ends_at > now())
ORDER BY u.email;

-- name: AddDelivery :exec
INSERT INTO mail_deliveries (notification_id, kind, to_user, to_address, lang, subject, body)
VALUES (@notification_id, @kind, @to_user, @to_address, @lang, @subject, @body);

-- name: AddAppDelivery :execrows
-- A product's message; one it handed over before (the same ref) is not added again.
INSERT INTO mail_deliveries (kind, to_user, to_address, lang, subject, body, app, ref, html, calendar)
VALUES (@kind, @to_user, @to_address, @lang, @subject, @body, @app, @ref, @html, @calendar)
ON CONFLICT (app, ref) WHERE ref IS NOT NULL DO NOTHING;

-- name: AppDeliveriesSince :one
SELECT count(*) FROM mail_deliveries WHERE app = @app AND created_at > @since;

-- name: DueDeliveries :many
SELECT * FROM mail_deliveries WHERE state = 'waiting' AND run_after <= now() ORDER BY run_after, id LIMIT 20 FOR UPDATE SKIP LOCKED;

-- name: DeliverySent :exec
UPDATE mail_deliveries SET state = 'sent', attempts = attempts + 1, sent_at = now(), last_error = '' WHERE id = $1;

-- name: DeliveryFailed :exec
-- Waits for the next attempt, or gives up when @wait_seconds is 0.
UPDATE mail_deliveries SET attempts = attempts + 1, last_error = @last_error,
  state = CASE WHEN @wait_seconds::int = 0 THEN 'failed' ELSE 'waiting' END,
  run_after = now() + make_interval(secs => @wait_seconds::int)
WHERE id = @id;

-- name: ResendDelivery :execrows
UPDATE mail_deliveries SET state = 'waiting', attempts = 0, run_after = now(), last_error = '' WHERE id = $1 AND state = 'failed';

-- name: ListDeliveries :many
SELECT d.id, d.kind, d.to_user, d.to_address, d.subject, d.state, d.attempts, d.last_error, d.created_at, d.sent_at, d.run_after, count(*) OVER () AS total
FROM mail_deliveries d
WHERE d.created_at >= @since::timestamptz
  AND (@state::text = '' OR d.state = @state)
  AND (@search::text = '' OR strpos(lower(d.to_address), lower(@search)) > 0 OR strpos(lower(d.subject), lower(@search)) > 0)
ORDER BY d.created_at DESC, d.id LIMIT @page_size OFFSET @skip;

-- name: ListNotifications :many
SELECT n.id, n.topic, n.kind, n.data, n.created_at,
       (n.created_at > coalesce((SELECT r.read_until FROM notification_reads r WHERE r.user_id = @user_id), '-infinity'))::bool AS unread
FROM notifications n
WHERE n.shown AND n.topic = ANY(@topics::text[]) AND (@topic::text = '' OR n.topic = @topic)
ORDER BY n.created_at DESC, n.id LIMIT 20;

-- name: CountUnread :one
SELECT count(*) FROM notifications n
WHERE n.shown AND n.topic = ANY(@topics::text[])
  AND n.created_at > coalesce((SELECT r.read_until FROM notification_reads r WHERE r.user_id = @user_id), '-infinity');

-- name: MarkRead :exec
INSERT INTO notification_reads (user_id, read_until) VALUES ($1, now()) ON CONFLICT (user_id) DO UPDATE SET read_until = now();

-- name: ForgetOldNotifications :exec
WITH old AS (DELETE FROM mail_deliveries WHERE created_at < now() - interval '90 days' AND state <> 'waiting')
DELETE FROM notifications WHERE created_at < now() - interval '90 days';

-- name: RaiseNotification :one
-- Records something once: a second call with the same kind and ref returns nothing.
INSERT INTO notifications (topic, kind, ref, data, shown) VALUES (@topic, @kind, @ref, @data, @shown::bool)
ON CONFLICT (kind, ref) DO NOTHING
RETURNING *;

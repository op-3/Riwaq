-- name: ListWebhooks :many
SELECT w.id, w.name, w.url, w.events, w.enabled, w.created_at, w.updated_at,
       d.state AS last_state, d.status AS last_status, d.last_error, d.created_at AS last_at
FROM webhooks w
LEFT JOIN webhook_deliveries d ON d.id = (SELECT x.id FROM webhook_deliveries x WHERE x.webhook_id = w.id ORDER BY x.created_at DESC, x.id DESC LIMIT 1)
ORDER BY w.created_at;

-- name: GetWebhook :one
SELECT * FROM webhooks WHERE id = $1;

-- name: LockWebhook :one
SELECT * FROM webhooks WHERE id = $1 FOR UPDATE;

-- name: CountWebhooks :one
SELECT count(*) FROM webhooks;

-- name: InsertWebhook :exec
INSERT INTO webhooks (id, name, url, secret, events, created_by) VALUES (@id, @name, @url, @secret, @events, @created_by);

-- name: UpdateWebhook :exec
UPDATE webhooks SET name = @name, url = @url, events = @events, enabled = @enabled, updated_at = now() WHERE id = @id;

-- name: SetWebhookSecret :exec
UPDATE webhooks SET secret = @secret, updated_at = now() WHERE id = @id;

-- name: DeleteWebhook :exec
DELETE FROM webhooks WHERE id = $1;

-- name: WebhooksFor :many
-- The switched-on webhooks that asked for this event.
SELECT id FROM webhooks WHERE enabled AND @event::text = ANY(events);

-- name: AddWebhookDelivery :exec
INSERT INTO webhook_deliveries (id, webhook_id, event, body) VALUES (@id, @webhook_id, @event, @body);

-- name: DueWebhookDeliveries :many
SELECT d.id, d.webhook_id, d.event, d.body, d.attempts, w.url, w.secret, w.enabled
FROM webhook_deliveries d JOIN webhooks w ON w.id = d.webhook_id
WHERE d.state = 'waiting' AND d.run_after <= now()
ORDER BY d.run_after LIMIT 10 FOR UPDATE OF d SKIP LOCKED;

-- name: WebhookDelivered :exec
UPDATE webhook_deliveries SET state = 'sent', attempts = attempts + 1, status = @status, ms = @ms, last_error = '', done_at = now() WHERE id = @id;

-- name: WebhookNotDelivered :exec
-- Waits and tries again, or gives up when there is no wait left.
UPDATE webhook_deliveries SET attempts = attempts + 1, status = @status, ms = @ms, last_error = @last_error,
  state = CASE WHEN @wait_seconds::int > 0 THEN 'waiting' ELSE 'failed' END,
  run_after = now() + make_interval(secs => @wait_seconds::int),
  done_at = CASE WHEN @wait_seconds::int > 0 THEN NULL ELSE now() END
WHERE id = @id;

-- name: RecentWebhookDeliveries :many
SELECT id, event, state, attempts, status, ms, last_error, created_at, done_at, run_after FROM webhook_deliveries WHERE webhook_id = $1 ORDER BY created_at DESC, id DESC LIMIT 20;

-- name: ForgetOldWebhookDeliveries :exec
DELETE FROM webhook_deliveries WHERE created_at < now() - interval '90 days';

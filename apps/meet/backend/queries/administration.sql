-- name: GetSetting :one
SELECT data FROM settings WHERE key = $1;

-- name: PutSetting :exec
INSERT INTO settings (key, data, updated_by) VALUES (@key, @data, @updated_by)
ON CONFLICT (key) DO UPDATE SET data = EXCLUDED.data, updated_by = EXCLUDED.updated_by, updated_at = now();

-- name: ListServers :many
SELECT * FROM media_servers ORDER BY priority, name;

-- name: GetServer :one
SELECT * FROM media_servers WHERE id = $1;

-- name: CreateServer :one
INSERT INTO media_servers (id, name, url, api_url, api_key, api_secret, grp, priority, max_people, state, metrics_url)
VALUES (@id, @name, @url, @api_url, @api_key, @api_secret, @grp, @priority, @max_people, @state, @metrics_url)
RETURNING *;

-- name: UpdateServer :one
UPDATE media_servers SET name = @name, url = @url, api_url = @api_url, api_key = @api_key, api_secret = @api_secret,
  grp = @grp, priority = @priority, max_people = @max_people, metrics_url = @metrics_url, updated_at = now()
WHERE id = @id RETURNING *;

-- name: SetServerState :one
UPDATE media_servers SET state = @state, updated_at = now() WHERE id = @id RETURNING *;

-- name: SetServerTest :exec
UPDATE media_servers SET tested_at = now(), test = @test WHERE id = @id;

-- name: DeleteServer :execrows
DELETE FROM media_servers WHERE id = $1;

-- name: ListRelays :many
SELECT * FROM relays ORDER BY builtin DESC, name;

-- name: CreateRelay :one
INSERT INTO relays (id, name, urls, secret, enabled, builtin) VALUES (@id, @name, @urls, @secret, @enabled, @builtin) RETURNING *;

-- name: UpdateRelay :one
UPDATE relays SET name = @name, urls = @urls, secret = @secret, enabled = @enabled WHERE id = @id RETURNING *;

-- name: DeleteRelay :execrows
DELETE FROM relays WHERE id = $1 AND NOT builtin;

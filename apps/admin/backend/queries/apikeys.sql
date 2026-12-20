-- name: InsertAPIKey :one
INSERT INTO api_keys (name, hash, tail, role_id, created_by, expires_at)
VALUES (@name, @hash, @tail, @role_id, @created_by, now() + make_interval(days => @days::int)) RETURNING id, expires_at;

-- name: ListAPIKeys :many
SELECT k.id, k.name, k.tail, k.role_id, r.name AS role_name, r.key AS role_key, k.created_at, k.expires_at, k.last_used_at,
       COALESCE(NULLIF(trim(u.first_name || ' ' || u.last_name), ''), u.email, '')::text AS created_by
FROM api_keys k JOIN roles r ON r.id = k.role_id LEFT JOIN users u ON u.id = k.created_by
WHERE k.revoked_at IS NULL ORDER BY k.created_at DESC;

-- name: CountAPIKeys :one
SELECT count(*) FROM api_keys WHERE revoked_at IS NULL;

-- name: RevokeAPIKey :one
UPDATE api_keys SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL RETURNING name;

-- name: FindAPIKey :one
SELECT id, name, role_id FROM api_keys WHERE hash = $1 AND revoked_at IS NULL AND expires_at > now();

-- name: TouchAPIKey :exec
UPDATE api_keys SET last_used_at = now() WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute');

-- name: KeyGrants :many
-- What a key may do: its role's permissions for the whole organization. "Own department" means nothing for a program.
SELECT r.require_fresh_signin, rp.area, rp.action FROM roles r JOIN role_permissions rp ON rp.role_id = r.id WHERE r.id = $1 AND rp.scope = 'all';

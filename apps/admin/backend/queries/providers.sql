-- name: ListProviders :many
SELECT * FROM identity_providers ORDER BY lower(name);

-- name: GetProvider :one
SELECT * FROM identity_providers WHERE id = $1;

-- name: LockProvider :one
SELECT * FROM identity_providers WHERE id = $1 FOR UPDATE;

-- name: InsertProvider :one
INSERT INTO identity_providers (alias, name, kind, host, enabled, second_step, main, updated_by)
VALUES (@alias, @name, @kind, @host, @enabled, @second_step, @main, @updated_by) RETURNING id;

-- name: UpdateProvider :exec
-- A saved change starts a new chapter: an older failure no longer says anything about the new settings.
UPDATE identity_providers SET name = @name, host = @host, enabled = @enabled, second_step = @second_step, main = @main, updated_by = @updated_by, updated_at = now() WHERE id = @id;

-- name: OtherMainProviders :many
SELECT * FROM identity_providers WHERE main AND id <> @id FOR UPDATE;

-- name: NotMainProvider :exec
UPDATE identity_providers SET main = false WHERE id = $1;

-- name: DeleteProvider :exec
DELETE FROM identity_providers WHERE id = $1;

-- name: ProviderWorked :exec
UPDATE identity_providers SET last_ok_at = @at WHERE alias = @alias AND (last_ok_at IS NULL OR last_ok_at < @at);

-- name: ProviderFailed :exec
UPDATE identity_providers SET last_error_at = @at, last_error = @error WHERE alias = @alias AND (last_error_at IS NULL OR last_error_at < @at);

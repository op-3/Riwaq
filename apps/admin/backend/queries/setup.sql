-- name: SetupState :one
SELECT * FROM setup_state WHERE id;

-- name: LockSetupState :one
-- Every change reads the row this way first, so that two requests can't interleave.
SELECT * FROM setup_state WHERE id FOR UPDATE;

-- name: SetupWrongCode :exec
-- Five wrong codes within ten minutes close the door for ten minutes.
UPDATE setup_state SET
  failures      = CASE WHEN first_failure IS NULL OR first_failure < now() - interval '10 minutes' THEN 1 ELSE failures + 1 END,
  first_failure = CASE WHEN first_failure IS NULL OR first_failure < now() - interval '10 minutes' THEN now() ELSE first_failure END,
  locked_until  = CASE WHEN (CASE WHEN first_failure IS NULL OR first_failure < now() - interval '10 minutes' THEN 1 ELSE failures + 1 END) >= 5
                       THEN now() + interval '10 minutes' ELSE locked_until END,
  updated_at = now()
WHERE id;

-- name: SetupSignedIn :exec
UPDATE setup_state SET session_hash = @session_hash, session_seen = now(), failures = 0, first_failure = NULL, locked_until = NULL, updated_at = now() WHERE id;

-- name: SetupSeen :exec
UPDATE setup_state SET session_seen = now() WHERE id AND session_hash = @session_hash;

-- name: SaveSetupAnswers :exec
UPDATE setup_state SET answers = @answers, sealed = @sealed, updated_at = now() WHERE id;

-- name: SaveSetupProgress :exec
UPDATE setup_state SET phase = @phase, progress = @progress, updated_at = now() WHERE id;

-- name: FinishSetup :exec
-- The secrets go; what was chosen stays, as a record. The session stays, so that the page that started the
-- install can show its end and close setup; nothing else is open to it any more.
UPDATE setup_state SET phase = 'done', progress = @progress, sealed = NULL, completed_at = now(), updated_at = now() WHERE id;

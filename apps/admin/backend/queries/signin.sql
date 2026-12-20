-- name: UserByKeycloakID :one
SELECT * FROM users WHERE keycloak_id = @keycloak_id::text;

-- name: AddSignInEvent :exec
INSERT INTO signin_events (id, at, user_id, app, session_id, ip, result) VALUES (@id, @at, @user_id, @app, @session_id, @ip, @result) ON CONFLICT DO NOTHING;

-- name: AddDevice :exec
INSERT INTO signin_devices (session_id, user_agent) VALUES (@session_id, @user_agent) ON CONFLICT (session_id) DO UPDATE SET user_agent = excluded.user_agent;

-- name: ForgetOldSignIns :exec
WITH d AS (DELETE FROM signin_devices WHERE signin_devices.at < now() - interval '90 days')
DELETE FROM signin_events WHERE signin_events.at < now() - interval '90 days';

-- name: SetTwoStep :exec
UPDATE users SET two_step = @methods::text[] WHERE id = @id AND two_step IS DISTINCT FROM @methods::text[];

-- name: AskForTwoStep :many
-- People whose state in Keycloak does not match the policy: covered and without a working second step,
-- or asked although the policy no longer wants it.
INSERT INTO identity_jobs (kind, user_id)
SELECT 'two_step', w.user_id FROM two_step_wanted(@who::text, @methods::text[], @ask::text, NULL) w JOIN users u ON u.id = w.user_id
WHERE w.action <> u.two_step_asked AND u.keycloak_id IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM identity_jobs j WHERE j.user_id = u.id AND j.kind = 'two_step' AND j.done_at IS NULL)
LIMIT 500 RETURNING id;

-- name: TwoStepWanted :one
SELECT w.action::text FROM two_step_wanted(@who::text, @methods::text[], @ask::text, @user_id::uuid) w;

-- name: SetTwoStepAsked :exec
UPDATE users SET two_step_asked = @action::text WHERE id = @id;

-- name: PeopleOfSessions :many
SELECT u.id, u.keycloak_id, u.email, u.first_name, u.last_name, u.photo_version,
       (@search::text = '' OR u.search LIKE '%' || replace(replace(replace(riwaq_fold(@search), '\', '\\'), '%', '\%'), '_', '\_') || '%')::bool AS hit
FROM users u WHERE u.keycloak_id = ANY(@ids::text[]);

-- name: Devices :many
SELECT session_id, user_agent FROM signin_devices WHERE session_id = ANY(@ids::text[]);

-- name: SignInHistory :many
SELECT e.id, e.at, e.user_id, e.app, e.ip, e.result, u.email, u.first_name, u.last_name, u.photo_version, d.user_agent, count(*) OVER () AS total
FROM signin_events e LEFT JOIN users u ON u.id = e.user_id LEFT JOIN signin_devices d ON d.session_id = e.session_id AND e.result = 'ok'
WHERE e.at >= @since::timestamptz
  AND (@result::text = '' OR (@result = 'failed' AND e.result IN ('wrong','locked','suspended')) OR e.result = @result)
  AND (sqlc.narg(user_id)::uuid IS NULL OR e.user_id = sqlc.narg(user_id))
  AND (@search::text = '' OR e.ip LIKE replace(replace(@search, '%', ''), '_', '') || '%'
       OR u.search LIKE '%' || replace(replace(replace(riwaq_fold(@search), '\', '\\'), '%', '\%'), '_', '\_') || '%')
ORDER BY e.at DESC, e.id LIMIT @page_size OFFSET @skip;

-- name: StartOfDay :one
-- Midnight where the organization is.
SELECT (date_trunc('day', now() AT TIME ZONE o.time_zone) AT TIME ZONE o.time_zone)::timestamptz FROM organization o;

-- name: SignInsByHour :many
-- A session counts once, although opening a second app makes another event.
SELECT extract(hour FROM f.at AT TIME ZONE (SELECT time_zone FROM organization))::int AS hour, count(*)::bigint AS sign_ins
FROM (SELECT session_id, min(signin_events.at) AS at FROM signin_events WHERE signin_events.at >= @since::timestamptz AND result = 'ok' GROUP BY session_id) f GROUP BY 1 ORDER BY 1;

-- name: SignInTotals :one
SELECT count(DISTINCT session_id) FILTER (WHERE result = 'ok')::bigint AS ok, count(DISTINCT user_id) FILTER (WHERE result = 'ok')::bigint AS people,
       count(*) FILTER (WHERE result IN ('wrong','locked','suspended'))::bigint AS failed
FROM signin_events WHERE at >= @since::timestamptz;

-- name: MostFailures :many
-- Who might be locked out now. Each is asked about at the sign-in service, so the list is bounded; those who were
-- refused for being locked come first, then the most recent failures, so that a busy day can't push a locked person out.
SELECT e.user_id, u.keycloak_id, u.email, u.first_name, u.last_name, count(*)::bigint AS failures, (array_agg(e.ip ORDER BY e.at DESC))[1]::text AS ip
FROM signin_events e JOIN users u ON u.id = e.user_id AND u.keycloak_id IS NOT NULL
WHERE e.at >= @since::timestamptz AND e.result IN ('wrong','locked') GROUP BY 1, 2, 3, 4, 5
ORDER BY bool_or(e.result = 'locked') DESC, max(e.at) DESC LIMIT 50;

-- name: TwoStepCoverage :one
SELECT count(*)::bigint AS people, count(*) FILTER (WHERE two_step && ARRAY['otp','webauthn'])::bigint AS two_step,
       count(*) FILTER (WHERE 'otp' = ANY(two_step))::bigint AS otp, count(*) FILTER (WHERE 'webauthn' = ANY(two_step))::bigint AS webauthn,
       count(*) FILTER (WHERE 'webauthn-passwordless' = ANY(two_step))::bigint AS passkey, count(*) FILTER (WHERE 'recovery-authn-codes' = ANY(two_step))::bigint AS recovery
FROM users WHERE status = 'active';

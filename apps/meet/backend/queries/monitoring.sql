-- name: Measured :exec
UPDATE attendance SET good_s = @good_s, fair_s = @fair_s, poor_s = @poor_s, causes = @causes, relayed_s = @relayed_s,
  rtt_ms = @rtt_ms, loss_pct = @loss_pct, reconnects = @reconnects, network = @network WHERE id = @id;

-- name: SessionUsed :exec
UPDATE sessions SET modes = @modes, features = @features WHERE id = @id;

-- name: AddSessionEvent :exec
INSERT INTO session_events (session_id, at, kind, name, data) VALUES (@session_id, @at, @kind, @name, @data);

-- name: SessionEvents :many
SELECT * FROM session_events WHERE session_id = @session_id ORDER BY id DESC LIMIT 200;

-- name: AddSample :exec
INSERT INTO server_samples (server_id, at, up, people, meetings, cpu_pct, memory_bytes, in_bps, out_bps)
VALUES (@server_id, @at, @up, @people, @meetings, @cpu_pct, @memory_bytes, @in_bps, @out_bps) ON CONFLICT DO NOTHING;

-- name: ForgetSamples :exec
DELETE FROM server_samples WHERE at < now() - interval '90 days';

-- name: ForgetServerEvents :exec
DELETE FROM server_events WHERE at < now() - interval '1 year';

-- name: ServerPeople :many
-- The most people on a server in each quarter of an hour, for its graph.
SELECT date_bin('15 minutes', at, 'epoch')::timestamptz AS at, max(people)::int AS people FROM server_samples
WHERE server_id = @server_id AND at >= @since GROUP BY 1 ORDER BY 1;

-- name: ServerPeaks :many
-- For each server, its processor's highest hour.
WITH h AS (
  SELECT server_id, date_trunc('hour', at) AS hour, avg(cpu_pct) AS cpu FROM server_samples
  WHERE at >= @since AND at < @until AND cpu_pct IS NOT NULL GROUP BY 1, 2)
SELECT DISTINCT ON (server_id) server_id, hour::timestamptz AS hour, cpu::real AS cpu FROM h ORDER BY server_id, cpu DESC;

-- name: AddServerEvent :exec
INSERT INTO server_events (server_id, server_name, kind, data) VALUES (@server_id, @server_name, @kind, @data);

-- name: ServerEvents :many
SELECT * FROM server_events WHERE (@server_id::text = '' OR server_id = @server_id) AND at >= @since ORDER BY at DESC, id DESC LIMIT 100;

-- name: SessionsBetween :many
-- Every session that started in the time, with what happened in it. The caller filters by department: Meet's database
-- doesn't hold the directory.
SELECT s.id, s.meeting_id, s.started_at, s.ended_at, s.ended_reason, s.peak, s.e2ee, s.modes, s.features, m.title, m.organizer_id,
  count(DISTINCT coalesce(a.user_id::text, a.guest_id::text, a.id::text))::int AS people,
  count(DISTINCT coalesce(a.guest_id::text, a.id::text)) FILTER (WHERE a.user_id IS NULL)::int AS guests,
  coalesce(sum(a.good_s), 0)::bigint AS good_s, coalesce(sum(a.fair_s), 0)::bigint AS fair_s, coalesce(sum(a.poor_s), 0)::bigint AS poor_s,
  coalesce(sum(a.reconnects), 0)::bigint AS reconnects,
  (SELECT count(*) FROM recordings r WHERE r.session_id = s.id AND r.state <> 'failed')::int AS recorded,
  (SELECT count(*) FROM recordings r WHERE r.session_id = s.id AND r.state = 'failed')::int AS record_failed
FROM sessions s JOIN meetings m ON m.id = s.meeting_id LEFT JOIN attendance a ON a.session_id = s.id
WHERE s.started_at >= @since AND s.started_at < @until
GROUP BY s.id, m.id ORDER BY s.started_at DESC LIMIT 20000;

-- name: VisitsBetween :many
SELECT a.*, s.started_at AS session_started, s.occurrence_start, m.starts_at AS meeting_starts FROM attendance a
JOIN sessions s ON s.id = a.session_id JOIN meetings m ON m.id = s.meeting_id
WHERE s.started_at >= @since AND s.started_at < @until ORDER BY a.joined_at LIMIT 200000;

-- name: PeakPerDay :many
-- The most people in meetings at one moment, day by day: people coming in count up, people leaving count down.
WITH moves AS (
  SELECT a.joined_at AS at, 1 AS n FROM attendance a WHERE a.joined_at >= @since AND a.joined_at < @until
  UNION ALL SELECT coalesce(b.left_at, now()) AS at, -1 AS n FROM attendance b WHERE b.joined_at >= @since AND b.joined_at < @until),
running AS (SELECT at, sum(n) OVER (ORDER BY at, n DESC ROWS UNBOUNDED PRECEDING) AS people FROM moves)
SELECT to_char(at AT TIME ZONE @zone::text, 'YYYY-MM-DD') AS day, max(people)::int AS people FROM running GROUP BY 1 ORDER BY 1;

-- name: AllRecordings :many
SELECT * FROM recordings WHERE state <> 'deleted' ORDER BY started_at DESC LIMIT 2000;

-- name: RecordingTotals :one
SELECT count(*) FILTER (WHERE state NOT IN ('deleted', 'failed'))::int AS kept,
  coalesce(sum(size) FILTER (WHERE state = 'completed'), 0)::bigint AS bytes,
  count(*) FILTER (WHERE state = 'deleted' AND reason = 'retention' AND updated_at >= date_trunc('month', now()))::int AS retired,
  count(*) FILTER (WHERE state = 'processing')::int AS waiting,
  count(*) FILTER (WHERE state = 'failed')::int AS failed,
  count(*) FILTER (WHERE state IN ('starting', 'recording'))::int AS running,
  (SELECT r.saved_at FROM recordings r WHERE r.saved_at IS NOT NULL ORDER BY r.saved_at DESC LIMIT 1) AS last_saved
FROM recordings;

-- name: ListGroups :many
SELECT * FROM server_groups ORDER BY others, name;

-- name: CreateGroup :one
INSERT INTO server_groups (name, networks, fallback, others) VALUES (@name, @networks, @fallback, @others) RETURNING *;

-- name: UpdateGroup :one
UPDATE server_groups SET name = @name, networks = @networks, fallback = @fallback, others = @others WHERE id = @id RETURNING *;

-- name: ClearOthers :exec
UPDATE server_groups SET others = false WHERE others;

-- name: RenameServersGroup :exec
WITH own AS (
  UPDATE settings SET data = jsonb_set(data, '{group}', to_jsonb(@new_name::text))
  WHERE key = 'builtin' AND data ->> 'group' = @old_name::text)
UPDATE media_servers SET grp = @new_name::text WHERE grp = @old_name::text;

-- name: DeleteGroup :one
DELETE FROM server_groups WHERE id = $1 RETURNING name;

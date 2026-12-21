-- name: CreateMeeting :one
INSERT INTO meetings (code, kind, title, description, organizer_id, starts_at, minutes, time_zone, repeat, access, waiting_room, e2ee, settings)
VALUES (@code, @kind, @title, @description, @organizer_id, @starts_at, @minutes, @time_zone, @repeat, @access, @waiting_room, @e2ee, @settings)
ON CONFLICT (code) DO NOTHING
RETURNING *;

-- name: GetMeeting :one
SELECT * FROM meetings WHERE id = $1;

-- name: GetMeetingByCode :one
SELECT * FROM meetings WHERE code = $1;

-- name: LockMeeting :one
SELECT * FROM meetings WHERE id = $1 FOR UPDATE;

-- name: UpdateMeeting :one
UPDATE meetings SET title = @title, description = @description, starts_at = @starts_at, minutes = @minutes,
  time_zone = @time_zone, repeat = @repeat, access = @access, waiting_room = @waiting_room, e2ee = @e2ee,
  settings = @settings, updated_at = now(), version = version + 1
WHERE id = @id
RETURNING *;

-- name: CancelMeeting :exec
UPDATE meetings SET cancelled_at = now(), updated_at = now(), version = version + 1 WHERE id = $1;

-- name: TouchMeeting :exec
UPDATE meetings SET updated_at = now(), version = version + 1 WHERE id = $1;

-- name: ScheduledFor :many
-- Scheduled meetings a person organizes or is invited to that may have an occurrence before @before: a series
-- that started earlier may still be running.
SELECT m.* FROM meetings m
WHERE m.kind = 'scheduled' AND m.cancelled_at IS NULL AND m.starts_at < @before::timestamptz
  AND (m.repeat IS NOT NULL OR m.starts_at + make_interval(mins => m.minutes) > @after::timestamptz
       OR EXISTS (SELECT 1 FROM occurrence_changes c WHERE c.meeting_id = m.id))
  AND (m.organizer_id = @user_id OR EXISTS (SELECT 1 FROM invitees i WHERE i.meeting_id = m.id AND i.user_id = @user_id))
ORDER BY m.starts_at, m.id
LIMIT 500;

-- name: InstantOf :many
-- Instant meetings a person started that are still open to come back to, newest first.
SELECT * FROM meetings WHERE kind = 'instant' AND organizer_id = $1 AND cancelled_at IS NULL AND created_at > now() - interval '1 day'
ORDER BY created_at DESC LIMIT 20;

-- name: ListInvitees :many
SELECT * FROM invitees WHERE meeting_id = $1 ORDER BY created_at, id;

-- name: InviteesOf :many
SELECT * FROM invitees WHERE meeting_id = ANY(@ids::uuid[]) ORDER BY meeting_id, created_at, id;

-- name: AddInvitee :one
INSERT INTO invitees (meeting_id, user_id, email, role) VALUES (@meeting_id, @user_id, @email, @role) RETURNING *;

-- name: SetInviteeRole :exec
UPDATE invitees SET role = @role WHERE id = @id;

-- name: RemoveInvitee :exec
DELETE FROM invitees WHERE id = $1;

-- name: Respond :execrows
UPDATE invitees SET response = @response WHERE meeting_id = @meeting_id AND user_id = @user_id;

-- name: InviteeFor :one
SELECT * FROM invitees WHERE meeting_id = @meeting_id AND user_id = @user_id;

-- name: InviteeByEmail :one
SELECT * FROM invitees WHERE meeting_id = @meeting_id AND lower(email) = lower(@email::text);

-- name: ChangesOf :many
SELECT * FROM occurrence_changes WHERE meeting_id = ANY(@ids::uuid[]);

-- name: PutChange :exec
INSERT INTO occurrence_changes (meeting_id, original_start, starts_at, minutes, cancelled)
VALUES (@meeting_id, @original_start, @starts_at, @minutes, @cancelled)
ON CONFLICT (meeting_id, original_start) DO UPDATE SET starts_at = EXCLUDED.starts_at, minutes = EXCLUDED.minutes, cancelled = EXCLUDED.cancelled;

-- name: ClearChanges :exec
DELETE FROM occurrence_changes WHERE meeting_id = $1;

-- name: LiveSession :one
SELECT * FROM sessions WHERE meeting_id = $1 AND ended_at IS NULL;

-- name: StartSession :one
INSERT INTO sessions (meeting_id, occurrence_start, e2ee) VALUES (@meeting_id, @occurrence_start, @e2ee)
ON CONFLICT (meeting_id) WHERE ended_at IS NULL DO NOTHING
RETURNING *;

-- name: EndSession :exec
UPDATE sessions SET ended_at = now(), ended_by = @ended_by, ended_reason = @ended_reason WHERE id = @id AND ended_at IS NULL;

-- name: EndOpenSessions :execrows
-- After a restart nobody is in any meeting: what was open ended then.
UPDATE sessions SET ended_at = now(), ended_reason = 'restart' WHERE ended_at IS NULL;

-- name: CloseOpenAttendance :exec
UPDATE attendance SET left_at = now(), left_reason = 'restart' WHERE left_at IS NULL;

-- name: SetPeak :exec
UPDATE sessions SET peak = GREATEST(peak, @peak) WHERE id = @id;

-- name: SetLocked :exec
UPDATE sessions SET locked = @locked WHERE id = @id;

-- name: SetCohosts :exec
UPDATE sessions SET cohosts = @cohosts WHERE id = @id;

-- name: Join :one
INSERT INTO attendance (session_id, user_id, guest_id, name, role) VALUES (@session_id, @user_id, @guest_id, @name, @role) RETURNING id;

-- name: Leave :exec
UPDATE attendance SET left_at = now(), left_reason = @left_reason WHERE id = @id AND left_at IS NULL;

-- name: Attendance :many
SELECT * FROM attendance WHERE session_id = $1 ORDER BY joined_at, id;

-- name: SessionsOf :many
SELECT * FROM sessions WHERE meeting_id = $1 ORDER BY started_at DESC LIMIT 100;

-- name: GetSession :one
SELECT * FROM sessions WHERE id = $1;

-- name: History :many
-- Sessions a person was in or organized, newest first.
SELECT s.id AS session_id, s.started_at, s.ended_at, s.ended_reason, s.peak, s.e2ee, m.id AS meeting_id, m.title, m.code, m.kind, m.organizer_id,
  (SELECT count(DISTINCT coalesce(a.user_id::text, a.guest_id::text, a.id::text)) FROM attendance a WHERE a.session_id = s.id)::int AS people
FROM sessions s JOIN meetings m ON m.id = s.meeting_id
WHERE s.ended_at IS NOT NULL AND s.started_at < @before
  AND (m.organizer_id = @user_id OR EXISTS (SELECT 1 FROM attendance a WHERE a.session_id = s.id AND a.user_id = @user_id))
ORDER BY s.started_at DESC, s.id DESC
LIMIT @lim;

-- name: CreateGuest :one
INSERT INTO guests (meeting_id, name, pass_hash, invitee_id, expires_at) VALUES (@meeting_id, @name, @pass_hash, @invitee_id, @expires_at) RETURNING *;

-- name: GuestByPass :one
SELECT * FROM guests WHERE pass_hash = $1 AND expires_at > now();

-- name: ForgetGuests :execrows
DELETE FROM guests WHERE expires_at < now() - interval '1 day';

-- name: GetPreferences :one
SELECT data FROM preferences WHERE user_id = $1;

-- name: PutPreferences :exec
INSERT INTO preferences (user_id, data) VALUES ($1, $2) ON CONFLICT (user_id) DO UPDATE SET data = EXCLUDED.data, updated_at = now();

-- name: QueueMail :exec
INSERT INTO mail_outbox (ref, kind, meeting_id, to_user, to_address, lang, subject, body, html, calendar)
VALUES (@ref, @kind, @meeting_id, @to_user, @to_address, @lang, @subject, @body, @html, @calendar)
ON CONFLICT (ref) DO NOTHING;

-- name: DueMail :many
SELECT * FROM mail_outbox WHERE run_after <= now() ORDER BY run_after, id LIMIT 20 FOR UPDATE SKIP LOCKED;

-- name: MailSent :exec
DELETE FROM mail_outbox WHERE id = $1;

-- name: MailLater :exec
UPDATE mail_outbox SET attempts = attempts + 1, run_after = now() + make_interval(secs => @wait_seconds) WHERE id = @id;

-- name: Audit :exec
INSERT INTO audit_outbox (actor_id, action, meeting_id, name, data) VALUES (@actor_id, @action, @meeting_id, @name, @data);

-- name: PendingAudit :many
SELECT * FROM audit_outbox ORDER BY at, id LIMIT 200;

-- name: AuditSent :exec
DELETE FROM audit_outbox WHERE id = ANY(@ids::uuid[]);

-- name: AddChat :exec
INSERT INTO chat_messages (session_id, user_id, guest_id, name, text, sent_at)
VALUES (@session_id, @user_id, @guest_id, @name, @text, @sent_at);

-- name: SessionChat :many
SELECT * FROM chat_messages WHERE session_id = @session_id ORDER BY sent_at, id;

-- name: AddRecording :one
INSERT INTO recordings (meeting_id, session_id, part, owner_id, started_by, title, server_id, room, file, started_at)
VALUES (@meeting_id, @session_id, @part, @owner_id, @started_by, @title, @server_id, @room, @file, @started_at) RETURNING *;

-- name: GetRecording :one
SELECT * FROM recordings WHERE id = $1;

-- name: RecordingStarted :exec
UPDATE recordings SET egress_id = @egress_id, updated_at = now() WHERE id = @id;

-- name: SetRecordingState :one
UPDATE recordings SET state = @state, reason = @reason, ended_at = coalesce(ended_at, sqlc.narg(ended_at)),
  size = coalesce(sqlc.narg(size), size), duration_ms = coalesce(sqlc.narg(duration_ms), duration_ms),
  next_try = sqlc.narg(next_try), updated_at = now()
WHERE id = @id RETURNING *;

-- name: ActiveRecordings :many
SELECT * FROM recordings WHERE state IN ('starting', 'recording') ORDER BY started_at;

-- name: RecordingsToSave :many
SELECT * FROM recordings WHERE state = 'processing' AND (next_try IS NULL OR next_try <= now()) ORDER BY started_at LIMIT 5;

-- name: RecordingUpload :exec
UPDATE recordings SET drive_upload = @drive_upload, updated_at = now() WHERE id = @id;

-- name: RecordingTried :exec
UPDATE recordings SET tries = tries + 1, next_try = @next_try, reason = @reason, updated_at = now() WHERE id = @id;

-- name: RecordingSaved :one
UPDATE recordings SET state = 'completed', reason = '', drive_item = @drive_item, drive_link = @drive_link, saved_at = now(), next_try = NULL, updated_at = now()
WHERE id = @id RETURNING *;

-- name: RecordingsFor :many
-- The recordings a person may see under the organization's rule (access): their own meetings' always; with
-- "meeting" those of meetings they were invited to or came to; with "organization" every one.
SELECT r.* FROM recordings r JOIN meetings m ON m.id = r.meeting_id
WHERE r.state <> 'deleted' AND (sqlc.narg(only_meeting)::uuid IS NULL OR r.meeting_id = sqlc.narg(only_meeting)) AND (
  m.organizer_id = @user_id
  OR @access::text = 'organization'
  OR @access::text = 'meeting' AND (
    EXISTS (SELECT 1 FROM invitees i WHERE i.meeting_id = m.id AND i.user_id = @user_id)
    OR EXISTS (SELECT 1 FROM attendance a JOIN sessions s ON s.id = a.session_id WHERE s.meeting_id = m.id AND a.user_id = @user_id)))
ORDER BY r.started_at DESC LIMIT 200;

-- name: RecordingViewers :many
-- Everyone in the organization who was invited to the meeting or came to it.
SELECT i.user_id::uuid FROM invitees i WHERE i.meeting_id = @meeting_id AND i.user_id IS NOT NULL
UNION
SELECT a.user_id::uuid FROM attendance a JOIN sessions s ON s.id = a.session_id WHERE s.meeting_id = @meeting_id AND a.user_id IS NOT NULL;

-- name: RecordingsPastKeeping :many
SELECT * FROM recordings WHERE state IN ('completed', 'failed') AND started_at < @before ORDER BY started_at LIMIT 50;

-- name: FailedFilesToForget :many
SELECT * FROM recordings WHERE state = 'failed' AND file <> '' AND updated_at < @before LIMIT 50;

-- name: ForgetRecordingFile :exec
UPDATE recordings SET file = '', updated_at = now() WHERE id = $1;

-- name: RecordingRate :one
-- Bytes a second of this installation's saved recordings, to say about how many hours of space are left.
SELECT coalesce(sum(size), 0)::bigint AS bytes, coalesce(sum(duration_ms), 0)::bigint AS ms
FROM recordings WHERE state IN ('completed', 'deleted') AND size > 0 AND duration_ms > 0;

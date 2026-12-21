-- +goose Up
-- riwaq:reversible
-- Meetings. A meeting is its link and its rules. A scheduled one has times; a repeating one has a rule that makes
-- its occurrences, some of which may be moved or cancelled on their own. A session is one time people were in it.

CREATE TABLE meetings (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  -- The code in its link: nine digits in three groups, such as 482-615-093, easy to type and to read out.
  code text NOT NULL UNIQUE CHECK (code ~ '^[0-9]{3}-[0-9]{3}-[0-9]{3}$'),
  kind text NOT NULL CHECK (kind IN ('instant', 'scheduled')),
  title text NOT NULL CHECK (length(btrim(title)) BETWEEN 1 AND 200),
  description text NOT NULL DEFAULT '' CHECK (length(description) <= 5000),
  organizer_id uuid NOT NULL,
  -- A scheduled meeting's first start and length, and the time zone its times and repeats are counted in.
  starts_at timestamptz,
  minutes integer CHECK (minutes BETWEEN 5 AND 1440),
  time_zone text NOT NULL DEFAULT 'UTC' CHECK (length(time_zone) BETWEEN 1 AND 64),
  -- {"freq": "daily"|"weekly"|"monthly", "interval": n, "days": [0-6], "until": "YYYY-MM-DD", "count": n}
  repeat jsonb,
  -- Who may come in with the link: invited people and guests, anyone in the organization, or invited people only.
  access text NOT NULL CHECK (access IN ('invited_and_guests', 'organization', 'invited')),
  waiting_room text NOT NULL CHECK (waiting_room IN ('off', 'guests', 'everyone')),
  e2ee boolean NOT NULL DEFAULT false,
  -- What people may do in it: {"share": "everyone"|"hosts", "chat": ..., "reactions": bool, "mutedOnJoin": bool,
  -- "record": bool, "captions": bool, "breakout": bool}. Hosts may change these during the meeting.
  settings jsonb NOT NULL DEFAULT '{}',
  cancelled_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  -- Raised by every change: a change made from an older copy is refused, so two people editing can't lose work.
  version integer NOT NULL DEFAULT 1,
  CHECK (kind = 'instant' OR (starts_at IS NOT NULL AND minutes IS NOT NULL)),
  CHECK (repeat IS NULL OR kind = 'scheduled')
);
CREATE INDEX meetings_organizer ON meetings (organizer_id, starts_at);
CREATE INDEX meetings_scheduled ON meetings (starts_at) WHERE kind = 'scheduled' AND cancelled_at IS NULL;

-- People invited: someone in the directory, or a guest by email address. Co-hosts can run the meeting with its
-- organizer. Each has a key for the link in their invitation.
CREATE TABLE invitees (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  meeting_id uuid NOT NULL REFERENCES meetings ON DELETE CASCADE,
  user_id uuid,
  email text CHECK (email IS NULL OR (length(email) <= 254 AND email ~ '^[^@\s]+@[^@\s]+$')),
  role text NOT NULL DEFAULT 'member' CHECK (role IN ('cohost', 'member')),
  response text NOT NULL DEFAULT 'none' CHECK (response IN ('none', 'yes', 'no', 'maybe')),
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK ((user_id IS NULL) <> (email IS NULL)),
  CHECK (user_id IS NOT NULL OR role = 'member') -- a guest can't run a meeting
);
CREATE UNIQUE INDEX invitees_person ON invitees (meeting_id, user_id) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX invitees_email ON invitees (meeting_id, lower(email)) WHERE email IS NOT NULL;
CREATE INDEX invitees_of ON invitees (user_id) WHERE user_id IS NOT NULL;

-- One occurrence of a repeating meeting that was moved or cancelled alone ("this meeting only").
CREATE TABLE occurrence_changes (
  meeting_id uuid NOT NULL REFERENCES meetings ON DELETE CASCADE,
  original_start timestamptz NOT NULL,
  starts_at timestamptz,
  minutes integer CHECK (minutes BETWEEN 5 AND 1440),
  cancelled boolean NOT NULL DEFAULT false,
  PRIMARY KEY (meeting_id, original_start)
);

-- A time people were in the meeting: from the first person in to the last out, or until a host ended it.
CREATE TABLE sessions (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  meeting_id uuid NOT NULL REFERENCES meetings ON DELETE CASCADE,
  occurrence_start timestamptz, -- which occurrence of a scheduled meeting, if any
  started_at timestamptz NOT NULL DEFAULT now(),
  ended_at timestamptz,
  ended_by uuid,                -- a host who ended it for everyone
  ended_reason text CHECK (ended_reason IN ('empty', 'ended_by_host', 'ended_by_admin', 'time_limit', 'cancelled', 'restart')),
  peak integer NOT NULL DEFAULT 0,
  -- Live state that outlasts a restart of Meet: the meeting locked, people made co-host during it.
  locked boolean NOT NULL DEFAULT false,
  cohosts uuid[] NOT NULL DEFAULT '{}',
  e2ee boolean NOT NULL DEFAULT false
);
CREATE UNIQUE INDEX sessions_live ON sessions (meeting_id) WHERE ended_at IS NULL;
CREATE INDEX sessions_history ON sessions (started_at DESC);

-- Guests in a meeting. A guest pass lets its holder into that one meeting and nothing else, until it runs out;
-- only its hash is kept.
CREATE TABLE guests (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  meeting_id uuid NOT NULL REFERENCES meetings ON DELETE CASCADE,
  name text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 80),
  pass_hash bytea NOT NULL UNIQUE,
  invitee_id uuid REFERENCES invitees ON DELETE SET NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz NOT NULL
);
CREATE INDEX guests_expiry ON guests (expires_at);

-- Who was in each session and when. Someone who drops and comes back within the grace period keeps one row.
CREATE TABLE attendance (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  session_id uuid NOT NULL REFERENCES sessions ON DELETE CASCADE,
  user_id uuid,
  guest_id uuid REFERENCES guests ON DELETE SET NULL,
  name text NOT NULL,
  role text NOT NULL CHECK (role IN ('host', 'cohost', 'member', 'guest')),
  joined_at timestamptz NOT NULL DEFAULT now(),
  left_at timestamptz,
  left_reason text,
  CHECK (user_id IS NOT NULL OR guest_id IS NOT NULL OR role = 'guest')
);
CREATE INDEX attendance_session ON attendance (session_id, joined_at);
CREATE INDEX attendance_person ON attendance (user_id, joined_at DESC) WHERE user_id IS NOT NULL;

-- Each person's own defaults for new meetings and devices.
CREATE TABLE preferences (
  user_id uuid PRIMARY KEY,
  data jsonb NOT NULL DEFAULT '{}',
  updated_at timestamptz NOT NULL DEFAULT now()
);

-- Email waiting to be handed to Admin, which sends it with the organization's mail settings. Written in the same
-- transaction as the change it tells about; deleted once Admin has it. ref makes writing one twice harmless.
CREATE TABLE mail_outbox (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  ref text NOT NULL UNIQUE,
  kind text NOT NULL CHECK (kind IN ('invitation', 'update', 'cancellation')),
  meeting_id uuid,
  to_user uuid,
  to_address text NOT NULL,
  lang text NOT NULL CHECK (lang IN ('en', 'ar')),
  subject text NOT NULL,
  body text NOT NULL,
  html text NOT NULL DEFAULT '',
  calendar text NOT NULL DEFAULT '', -- an iCalendar invitation, attached for calendar programs
  attempts integer NOT NULL DEFAULT 0,
  run_after timestamptz NOT NULL DEFAULT now(),
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX mail_outbox_due ON mail_outbox (run_after);

-- Events for the organization's audit log, kept until Admin has them (as in Drive).
CREATE TABLE audit_outbox (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  at timestamptz NOT NULL DEFAULT now(),
  actor_id uuid,          -- none: Meet itself, or a guest
  action text NOT NULL,   -- such as meet.meeting_created
  meeting_id uuid,
  name text NOT NULL DEFAULT '',
  data jsonb NOT NULL DEFAULT '{}'
);

GRANT SELECT, INSERT, UPDATE, DELETE ON meetings, invitees, occurrence_changes, sessions, guests, attendance, preferences TO riwaq_meet_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON mail_outbox, audit_outbox TO riwaq_meet_app;

-- +goose Down
DROP TABLE audit_outbox, mail_outbox, preferences, attendance, guests, sessions, occurrence_changes, invitees, meetings;

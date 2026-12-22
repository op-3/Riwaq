-- +goose Up
-- riwaq:reversible
-- What administrators see of meetings and media servers. Every figure here was measured: reported by the pages of the
-- people in a meeting, or read from the media servers.

-- One line per visit: how long its connection was good, fair or poor, and why it wasn't.
ALTER TABLE attendance
  ADD COLUMN good_s integer NOT NULL DEFAULT 0,
  ADD COLUMN fair_s integer NOT NULL DEFAULT 0,
  ADD COLUMN poor_s integer NOT NULL DEFAULT 0,
  ADD COLUMN causes jsonb NOT NULL DEFAULT '{}', -- seconds not good, by cause: local, remote, device, server, relay
  ADD COLUMN relayed_s integer NOT NULL DEFAULT 0,
  ADD COLUMN rtt_ms real,                        -- averages over the measured time; none: never measured
  ADD COLUMN loss_pct real,
  ADD COLUMN reconnects integer NOT NULL DEFAULT 0,
  ADD COLUMN network text NOT NULL DEFAULT '';   -- the server group whose networks they came from

ALTER TABLE sessions
  ADD COLUMN modes jsonb NOT NULL DEFAULT '{}',  -- seconds in each connection mode: direct, host, sfu, none
  ADD COLUMN features text[] NOT NULL DEFAULT '{}'; -- used at least once: share, recording, captions, breakout

-- What happened in a meeting, for whoever looks for the reason of a problem. Never what was said.
CREATE TABLE session_events (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  session_id uuid NOT NULL REFERENCES sessions ON DELETE CASCADE,
  at timestamptz NOT NULL DEFAULT now(),
  kind text NOT NULL CHECK (length(kind) BETWEEN 1 AND 40),
  name text NOT NULL DEFAULT '', -- whom it is about
  data jsonb NOT NULL DEFAULT '{}'
);
CREATE INDEX session_events_session ON session_events (session_id, id);
CREATE INDEX session_events_at ON session_events (at);

-- A media server once a minute. server_id is text: "builtin" is the one installed with Meet.
CREATE TABLE server_samples (
  server_id text NOT NULL,
  at timestamptz NOT NULL,
  up boolean NOT NULL,
  people integer NOT NULL,
  meetings integer NOT NULL,
  cpu_pct real,        -- none: this server's figures can't be read
  memory_bytes bigint,
  in_bps bigint,
  out_bps bigint,
  PRIMARY KEY (server_id, at)
);
CREATE INDEX server_samples_at ON server_samples (at);

CREATE TABLE server_events (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  server_id text NOT NULL,
  server_name text NOT NULL,
  at timestamptz NOT NULL DEFAULT now(),
  kind text NOT NULL CHECK (kind IN ('down', 'up', 'moved', 'drained', 'state')),
  data jsonb NOT NULL DEFAULT '{}'
);
CREATE INDEX server_events_at ON server_events (at DESC);

-- servers: how a server is chosen for a meeting ({"how": closest, least or fixed}). builtin: what an administrator set
-- for the server installed with Meet ({"group", "priority", "maxPeople", "state"}); its address and key are the
-- installation's.
ALTER TABLE settings DROP CONSTRAINT settings_key_check, ADD CONSTRAINT settings_key_check CHECK (key IN ('policy', 'media', 'servers', 'builtin'));

ALTER TABLE mail_outbox DROP CONSTRAINT mail_outbox_kind_check, ADD CONSTRAINT mail_outbox_kind_check
  CHECK (kind IN ('invitation', 'update', 'cancellation', 'recording_deleted'));

-- Where LiveKit's figures (Prometheus) are read, when an administrator gave the address.
ALTER TABLE media_servers ADD COLUMN metrics_url text NOT NULL DEFAULT '' CHECK (metrics_url = '' OR metrics_url ~ '^https?://');

-- Media servers of one place, and the networks of the people who should use them.
CREATE TABLE server_groups (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  name text NOT NULL UNIQUE CHECK (length(btrim(name)) BETWEEN 1 AND 60),
  networks cidr[] NOT NULL DEFAULT '{}',
  fallback uuid REFERENCES server_groups ON DELETE SET NULL, -- used when this group is full or down
  others boolean NOT NULL DEFAULT false,                     -- for guests and people from any other network
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK (fallback IS DISTINCT FROM id)
);
CREATE UNIQUE INDEX server_groups_others ON server_groups (others) WHERE others;

GRANT SELECT, INSERT, UPDATE, DELETE ON server_groups TO riwaq_meet_app;
GRANT SELECT, INSERT, DELETE ON session_events, server_samples, server_events TO riwaq_meet_app;

-- +goose Down
DELETE FROM mail_outbox WHERE kind = 'recording_deleted';
ALTER TABLE mail_outbox DROP CONSTRAINT mail_outbox_kind_check, ADD CONSTRAINT mail_outbox_kind_check
  CHECK (kind IN ('invitation', 'update', 'cancellation'));
DELETE FROM settings WHERE key IN ('servers', 'builtin');
ALTER TABLE settings DROP CONSTRAINT settings_key_check, ADD CONSTRAINT settings_key_check CHECK (key IN ('policy', 'media'));
DROP TABLE server_groups, server_events, server_samples, session_events;
ALTER TABLE media_servers DROP COLUMN metrics_url;
ALTER TABLE sessions DROP COLUMN modes, DROP COLUMN features;
ALTER TABLE attendance DROP COLUMN good_s, DROP COLUMN fair_s, DROP COLUMN poor_s, DROP COLUMN causes, DROP COLUMN relayed_s,
  DROP COLUMN rtt_ms, DROP COLUMN loss_pct, DROP COLUMN reconnects, DROP COLUMN network;

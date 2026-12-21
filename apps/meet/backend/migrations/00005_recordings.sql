-- +goose Up
-- riwaq:reversible
-- Recordings of meetings. Each part is one Egress recording on one media server (a meeting that moves to another
-- server while recording has several parts). The file is kept in the organizer's Drive; Meet keeps only where it is
-- and what happened to it.
CREATE TABLE recordings (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  meeting_id uuid NOT NULL REFERENCES meetings ON DELETE CASCADE,
  session_id uuid REFERENCES sessions ON DELETE SET NULL,
  part integer NOT NULL DEFAULT 1 CHECK (part >= 1),
  owner_id uuid NOT NULL,          -- the organizer: the recording goes to their Drive
  started_by uuid,
  title text NOT NULL,
  state text NOT NULL DEFAULT 'starting'
    CHECK (state IN ('starting', 'recording', 'processing', 'completed', 'failed', 'deleted')),
  reason text NOT NULL DEFAULT '',
  server_id text NOT NULL,
  room text NOT NULL,
  egress_id text NOT NULL DEFAULT '',
  file text NOT NULL,              -- its name in the recordings directory, until it is in Drive
  size bigint,
  duration_ms bigint,
  drive_upload uuid,
  drive_item uuid,
  drive_link text NOT NULL DEFAULT '', -- the organization link's token, when everyone in it may watch
  started_at timestamptz NOT NULL,
  ended_at timestamptz,
  saved_at timestamptz,
  tries integer NOT NULL DEFAULT 0,
  next_try timestamptz,
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX recordings_meeting ON recordings (meeting_id, started_at);
CREATE INDEX recordings_active ON recordings (state) WHERE state IN ('starting', 'recording', 'processing');
GRANT SELECT, INSERT, UPDATE ON recordings TO riwaq_meet_app;

-- +goose Down
DROP TABLE recordings;

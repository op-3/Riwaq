-- +goose Up
-- Releases found on GitHub. The manifest and its signature are kept exactly as downloaded; "verified" records the
-- outcome of checking them against the keys built into this version. The Agent checks again before it acts.
CREATE TABLE releases (
  version    text PRIMARY KEY CHECK (version ~ '^[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}(-[0-9A-Za-z.-]{1,40})?$'),
  tag        text NOT NULL,
  channel    text NOT NULL CHECK (channel IN ('stable', 'candidate')),
  published  timestamptz NOT NULL,
  manifest   bytea,
  signature  bytea,
  verified   boolean NOT NULL DEFAULT false,
  problem    text NOT NULL DEFAULT '',
  found_at   timestamptz NOT NULL DEFAULT now()
);

-- One row: the state of the last check and how updates are applied here. Automatic installation is off unless an
-- administrator turns it on.
CREATE TABLE update_settings (
  id          boolean PRIMARY KEY DEFAULT true CHECK (id),
  channel     text NOT NULL DEFAULT 'stable' CHECK (channel IN ('stable', 'candidate')),
  automatic   boolean NOT NULL DEFAULT false,
  window_day  smallint NOT NULL DEFAULT 5 CHECK (window_day BETWEEN 0 AND 7), -- 0 Sunday … 6 Saturday, 7 every day
  window_at   text NOT NULL DEFAULT '02:00' CHECK (window_at ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$'),
  window_hours smallint NOT NULL DEFAULT 3 CHECK (window_hours BETWEEN 1 AND 12),
  etag        text NOT NULL DEFAULT '',
  checked_at  timestamptz,
  check_state text NOT NULL DEFAULT 'never' CHECK (check_state IN ('never', 'ok', 'unconfigured', 'offline', 'rate_limited', 'failed')),
  retry_after timestamptz,
  -- An update planned for a time: the version and when.
  planned_version text,
  planned_at      timestamptz,
  planned_by      uuid REFERENCES users(id) ON DELETE SET NULL,
  planned_key     uuid
);
INSERT INTO update_settings DEFAULT VALUES;
GRANT SELECT, INSERT, UPDATE ON releases TO riwaq_admin_app;
GRANT SELECT, UPDATE ON update_settings TO riwaq_admin_app;

-- +goose Down
DROP TABLE update_settings;
DROP TABLE releases;

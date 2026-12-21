-- +goose Up
-- riwaq:reversible
-- The organization's rules for Meet and its media infrastructure. Administrators change them in Admin, which calls
-- Meet's internal API; they live here because Meet applies them on every request.

-- One row per area: policy (creating, guests, recording, sharing, encryption, captions) and media (modes and quality).
CREATE TABLE settings (
  key text PRIMARY KEY CHECK (key IN ('policy', 'media')),
  data jsonb NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now(),
  updated_by uuid
);

-- Media servers (LiveKit). The API secret is sealed with Meet's key and bound to the row's ID.
CREATE TABLE media_servers (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  name text NOT NULL UNIQUE CHECK (length(btrim(name)) BETWEEN 1 AND 80),
  url text NOT NULL CHECK (url ~ '^wss?://'),        -- what browsers connect to
  api_url text NOT NULL CHECK (api_url ~ '^https?://'), -- what Meet calls
  api_key text NOT NULL CHECK (length(api_key) BETWEEN 1 AND 200),
  api_secret bytea NOT NULL,
  grp text NOT NULL DEFAULT '' CHECK (length(grp) <= 60),
  priority integer NOT NULL DEFAULT 100 CHECK (priority BETWEEN 0 AND 1000),
  max_people integer NOT NULL DEFAULT 0 CHECK (max_people >= 0), -- 0: takes no new meetings
  state text NOT NULL DEFAULT 'active' CHECK (state IN ('active', 'draining', 'maintenance', 'disabled')),
  -- The last test an administrator ran, and its result: {"ok": bool, "code": "...", "ms": n, "version": "..."}.
  tested_at timestamptz,
  test jsonb,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);

-- Relays (TURN). The shared secret for time-limited credentials is sealed like a server's.
CREATE TABLE relays (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  name text NOT NULL UNIQUE CHECK (length(btrim(name)) BETWEEN 1 AND 80),
  urls text[] NOT NULL CHECK (cardinality(urls) BETWEEN 1 AND 8),
  secret bytea NOT NULL,
  enabled boolean NOT NULL DEFAULT true,
  builtin boolean NOT NULL DEFAULT false, -- the installation's own relay, configured by the installer
  created_at timestamptz NOT NULL DEFAULT now()
);

GRANT SELECT, INSERT, UPDATE, DELETE ON settings, media_servers, relays TO riwaq_meet_app;

-- +goose Down
DROP TABLE relays, media_servers, settings;

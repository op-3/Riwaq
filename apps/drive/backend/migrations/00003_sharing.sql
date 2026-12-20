-- +goose Up
-- riwaq:reversible
-- Sharing: roles given on an item to people and groups, links, requests for access, and the members of Shared
-- Drives. A role is 1 viewer, 2 contributor, 3 editor, 4 manager (internal/files Role).

-- A role given on a file or folder; on a folder it holds for everything inside, at any depth.
CREATE TABLE shares (
  item_id uuid NOT NULL REFERENCES items ON DELETE CASCADE,
  kind text NOT NULL CHECK (kind IN ('person', 'group')),
  principal_id uuid NOT NULL,
  role smallint NOT NULL CHECK (role BETWEEN 1 AND 4),
  until timestamptz, -- none: until it is taken back
  granted_by uuid NOT NULL,
  granted_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (item_id, kind, principal_id)
);
CREATE INDEX shares_principal ON shares (kind, principal_id);

-- Who may use a Shared Drive. Its files belong to the drive, not to the people who put them there.
CREATE TABLE members (
  space_id uuid NOT NULL REFERENCES spaces ON DELETE CASCADE,
  kind text NOT NULL CHECK (kind IN ('person', 'group')),
  principal_id uuid NOT NULL,
  role smallint NOT NULL CHECK (role BETWEEN 1 AND 4),
  added_by uuid NOT NULL,
  added_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (space_id, kind, principal_id)
);
CREATE INDEX members_principal ON members (kind, principal_id);

ALTER TABLE spaces ADD COLUMN description text NOT NULL DEFAULT '' CHECK (length(description) <= 500);

-- One link per file. The token is kept as its SHA-256, to find the link, and sealed with Drive's key, so that the
-- people who manage the file can copy the link again; never in plain text.
CREATE TABLE links (
  item_id uuid PRIMARY KEY REFERENCES items ON DELETE CASCADE,
  token_hash bytea NOT NULL UNIQUE CHECK (length(token_hash) = 32),
  token_sealed bytea NOT NULL,
  audience text NOT NULL CHECK (audience IN ('organization', 'outside')),
  download boolean NOT NULL DEFAULT true,
  password_hash text, -- argon2id; none: no password
  expires_at timestamptz,
  -- Wrong passwords: after ten the link waits a quarter of an hour.
  failures int NOT NULL DEFAULT 0,
  locked_until timestamptz,
  created_by uuid NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE access_requests (
  id uuid PRIMARY KEY,
  item_id uuid NOT NULL REFERENCES items ON DELETE CASCADE,
  requester_id uuid NOT NULL,
  message text NOT NULL DEFAULT '' CHECK (length(message) <= 500),
  state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'approved', 'denied')),
  created_at timestamptz NOT NULL DEFAULT now(),
  decided_by uuid,
  decided_at timestamptz,
  role smallint CHECK (role BETWEEN 1 AND 4),
  until timestamptz,
  CHECK ((state = 'pending') = (decided_at IS NULL))
);
CREATE UNIQUE INDEX access_requests_open ON access_requests (item_id, requester_id) WHERE state = 'pending';
CREATE INDEX access_requests_item ON access_requests (item_id, created_at DESC);

GRANT SELECT, INSERT, UPDATE, DELETE ON shares, members, links, access_requests TO riwaq_drive_app;

-- +goose Down
DROP TABLE access_requests;
DROP TABLE links;
ALTER TABLE spaces DROP COLUMN description;
DROP TABLE members;
DROP TABLE shares;

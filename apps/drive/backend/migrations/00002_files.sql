-- +goose Up
-- riwaq:reversible
-- Files and folders. Contents live in the object store under keys made by the server; this database says what
-- they are, where they are, and whose they are.

-- A space holds files: a person's My Drive (its ID is the person's) or a Shared Drive. Storage is counted per
-- space: every version of every file in it, in the trash or not. used_bytes and reserved_bytes change only under
-- the space's row lock, so uploads running at the same time can't together pass the quota.
CREATE TABLE spaces (
  id uuid PRIMARY KEY,
  kind text NOT NULL CHECK (kind IN ('personal', 'shared')),
  name text NOT NULL DEFAULT '' CHECK (length(name) <= 120),
  quota_bytes bigint CHECK (quota_bytes >= 0), -- a Shared Drive's own quota; a person's comes from the directory
  used_bytes bigint NOT NULL DEFAULT 0 CHECK (used_bytes >= 0),
  reserved_bytes bigint NOT NULL DEFAULT 0 CHECK (reserved_bytes >= 0),
  created_at timestamptz NOT NULL DEFAULT now(),
  created_by uuid NOT NULL
);

CREATE TABLE items (
  id uuid PRIMARY KEY,
  space_id uuid NOT NULL REFERENCES spaces,
  parent_id uuid REFERENCES items, -- none: at the top of the space
  kind text NOT NULL CHECK (kind IN ('folder', 'file')),
  name text NOT NULL CHECK (name <> '' AND length(name) <= 255 AND name NOT IN ('.', '..') AND strpos(name, '/') = 0 AND name !~ '[\x00-\x1f\x7f]'),
  -- Two names that read the same are the same name: Unicode normalization and case folding (Arabic has no case).
  name_key text GENERATED ALWAYS AS (casefold(normalize(name, NFKC))) STORED,
  owner_id uuid NOT NULL, -- the person who owns it in My Drive; who made it in a Shared Drive
  version_id uuid,        -- a file's current version
  size bigint NOT NULL DEFAULT 0 CHECK (size >= 0),
  mime text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  created_by uuid NOT NULL,
  modified_at timestamptz NOT NULL DEFAULT now(),
  modified_by uuid NOT NULL,
  -- In the trash: when, by whom, and which item was put there (the item itself, or the folder it was in).
  trashed_at timestamptz,
  trashed_by uuid,
  trash_root uuid REFERENCES items ON DELETE SET NULL,
  CHECK (parent_id IS DISTINCT FROM id),
  CHECK (kind = 'file' OR (version_id IS NULL AND size = 0)), -- a folder has no contents of its own
  CHECK ((trashed_at IS NULL) = (trashed_by IS NULL))
);
-- One name per place, among what is not in the trash.
CREATE UNIQUE INDEX items_name ON items (space_id, coalesce(parent_id, '00000000-0000-0000-0000-000000000000'), name_key) WHERE trashed_at IS NULL;
CREATE INDEX items_children ON items (space_id, parent_id) WHERE trashed_at IS NULL;
CREATE INDEX items_trash ON items (space_id, trashed_at) WHERE trashed_at IS NOT NULL AND trash_root = id;
CREATE INDEX items_recent ON items (modified_at DESC) WHERE trashed_at IS NULL AND kind = 'file';
-- Name search: trigram matching on the normalized name works for Arabic and English alike.
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE INDEX items_search ON items USING gin (name_key gin_trgm_ops) WHERE trashed_at IS NULL;

-- Every version of a file is a separate object; the file keeps its ID across versions.
CREATE TABLE versions (
  id uuid PRIMARY KEY,
  item_id uuid NOT NULL REFERENCES items ON DELETE CASCADE,
  n int NOT NULL CHECK (n > 0),
  object_key text NOT NULL UNIQUE CHECK (object_key ~ '^objects/[0-9a-f-]{36}$'),
  size bigint NOT NULL CHECK (size >= 0),
  -- For contents sent in one part, their SHA-256. For contents sent in parts (all of PartSize but the last), the
  -- SHA-256 of the parts' SHA-256s in order, as S3 defines a composite checksum; the store checked every part.
  sha256 bytea NOT NULL CHECK (length(sha256) = 32),
  parts int NOT NULL DEFAULT 1 CHECK (parts BETWEEN 1 AND 10000),
  mime text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  created_by uuid NOT NULL,
  UNIQUE (item_id, n)
);
ALTER TABLE items ADD FOREIGN KEY (version_id) REFERENCES versions DEFERRABLE INITIALLY DEFERRED;

-- An upload under way: its reservation, where the file will go, and the parts received. It belongs to the person
-- who started it; nobody else can add to it, see it or finish it.
CREATE TABLE uploads (
  id uuid PRIMARY KEY,
  owner_id uuid NOT NULL,
  space_id uuid NOT NULL REFERENCES spaces,
  parent_id uuid REFERENCES items ON DELETE CASCADE,
  item_id uuid REFERENCES items ON DELETE CASCADE, -- a new version of this file
  name text NOT NULL,
  size bigint NOT NULL CHECK (size >= 0),
  mime text NOT NULL DEFAULT '',
  object_key text NOT NULL UNIQUE,
  storage_upload text NOT NULL DEFAULT '', -- the store's ID of the upload in parts; none for a file of one part
  created_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz NOT NULL
);
CREATE INDEX uploads_expired ON uploads (expires_at);
CREATE TABLE upload_parts (
  upload_id uuid NOT NULL REFERENCES uploads ON DELETE CASCADE,
  n int NOT NULL CHECK (n BETWEEN 1 AND 10000),
  size bigint NOT NULL,
  sha256 bytea NOT NULL CHECK (length(sha256) = 32),
  etag text NOT NULL,
  PRIMARY KEY (upload_id, n)
);

CREATE TABLE favorites (
  user_id uuid NOT NULL,
  item_id uuid NOT NULL REFERENCES items ON DELETE CASCADE,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, item_id)
);

-- Objects no longer referenced, removed from the store by a background task. Written in the same transaction
-- that lets go of them, so a crash never leaves contents nobody can remove.
CREATE TABLE object_trash (
  object_key text PRIMARY KEY,
  storage_upload text NOT NULL DEFAULT '',
  queued_at timestamptz NOT NULL DEFAULT now()
);

-- What happened to files, as people may see it in a file's activity. Kept after the item is gone, with its name then.
CREATE TABLE activity (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  at timestamptz NOT NULL DEFAULT now(),
  actor_id uuid NOT NULL,
  action text NOT NULL,
  space_id uuid NOT NULL,
  item_id uuid NOT NULL,
  name text NOT NULL,
  data jsonb NOT NULL DEFAULT '{}'
);
CREATE INDEX activity_item ON activity (item_id, id DESC);
CREATE INDEX activity_space ON activity (space_id, id DESC);

GRANT SELECT, INSERT, UPDATE, DELETE ON spaces, items, versions, uploads, upload_parts, favorites, object_trash TO riwaq_drive_app;
GRANT SELECT, INSERT ON activity TO riwaq_drive_app;

-- +goose Down
DROP TABLE activity;
DROP TABLE object_trash;
DROP TABLE favorites;
DROP TABLE upload_parts;
DROP TABLE uploads;
ALTER TABLE items DROP COLUMN version_id;
DROP TABLE versions;
DROP TABLE items;
DROP TABLE spaces;

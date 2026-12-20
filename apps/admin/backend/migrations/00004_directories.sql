-- +goose Up
-- Connections to LDAP and Active Directory. Keycloak holds the password of the service account and reads the
-- directory. Admin turns the accounts that Keycloak found into people.
CREATE TABLE directories (
  id               uuid PRIMARY KEY DEFAULT uuidv7(),
  keycloak_id      text NOT NULL UNIQUE,
  name             text NOT NULL CHECK (name <> ''),
  kind             text NOT NULL CHECK (kind IN ('ad','ldap')),
  host             text NOT NULL,
  port             integer NOT NULL CHECK (port BETWEEN 1 AND 65535),
  tls              boolean NOT NULL,
  base_dn          text NOT NULL,
  bind_dn          text NOT NULL,
  filter           text NOT NULL DEFAULT '',
  enabled          boolean NOT NULL DEFAULT true,
  sync_minutes     integer NOT NULL DEFAULT 60 CHECK (sync_minutes BETWEEN 5 AND 1440),
  suspend_missing  boolean NOT NULL DEFAULT true,
  use_departments  boolean NOT NULL DEFAULT false,
  updated_by       uuid REFERENCES users ON DELETE SET NULL, -- departments are assigned with this person's permissions
  sync_at          timestamptz NOT NULL DEFAULT now(),       -- when the next synchronization starts
  confirm_missing  boolean NOT NULL DEFAULT false,           -- an administrator agreed to suspend many people at once
  tried_at         timestamptz, -- when the latest synchronization started
  ended_at         timestamptz, -- when it ended, with or without success
  synced_at        timestamptz, -- when one last succeeded
  last_error       text NOT NULL DEFAULT '',
  skipped          integer NOT NULL DEFAULT 0,               -- entries that could not become a person
  missing          integer NOT NULL DEFAULT 0,               -- people who left the directory and were not suspended
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX directories_name ON directories (lower(name));

ALTER TABLE users ADD COLUMN directory_id uuid REFERENCES directories ON DELETE RESTRICT,
  ADD COLUMN directory_entry text,
  ADD COLUMN left_directory_at timestamptz, -- suspended because the entry disappeared; ends when it returns
  ADD CHECK ((source = 'directory') = (directory_id IS NOT NULL)),
  ADD CHECK ((directory_id IS NULL) = (directory_entry IS NULL));
CREATE UNIQUE INDEX users_directory ON users (directory_id, directory_entry);

GRANT SELECT, INSERT, UPDATE, DELETE ON directories TO riwaq_admin_app;

-- +goose Down
ALTER TABLE users DROP COLUMN left_directory_at, DROP COLUMN directory_entry, DROP COLUMN directory_id;
DROP TABLE directories;

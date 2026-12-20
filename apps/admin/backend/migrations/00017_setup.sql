-- +goose Up
-- The setup wizard's state: one row, while the installation is set up and as a record afterwards.
-- Secrets the wizard collected (the first administrator's password, an email server's password) are sealed
-- with the installation's key and removed once setup is done.
CREATE TABLE setup_state (
  id            boolean PRIMARY KEY DEFAULT true CHECK (id),
  answers       jsonb NOT NULL DEFAULT '{}',
  sealed        bytea,
  phase         text NOT NULL DEFAULT 'collecting' CHECK (phase IN ('collecting','installing','failed','done')),
  progress      jsonb NOT NULL DEFAULT '{}',
  session_hash  bytea,                 -- SHA-256 of the one wizard session; a new sign-in replaces it
  session_seen  timestamptz,
  failures      integer NOT NULL DEFAULT 0,
  first_failure timestamptz,
  locked_until  timestamptz,
  updated_at    timestamptz NOT NULL DEFAULT now(),
  completed_at  timestamptz
);
INSERT INTO setup_state DEFAULT VALUES;

GRANT SELECT, UPDATE ON setup_state TO riwaq_admin_app;

-- +goose Down
DROP TABLE setup_state;

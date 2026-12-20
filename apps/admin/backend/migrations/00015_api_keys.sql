-- +goose Up
-- A key lets a program read from Admin. Only its SHA-256 is kept: the key has 256 random bits, so the hash can't be guessed back.
CREATE TABLE api_keys (
  id           uuid PRIMARY KEY DEFAULT uuidv7(),
  name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
  hash         bytea NOT NULL UNIQUE,
  tail         text NOT NULL,                      -- the last four characters, to tell keys apart
  role_id      uuid NOT NULL REFERENCES roles(id) ON DELETE CASCADE, -- without its role a key could do nothing
  created_by   uuid REFERENCES users(id) ON DELETE SET NULL,
  created_at   timestamptz NOT NULL DEFAULT now(),
  expires_at   timestamptz NOT NULL,
  last_used_at timestamptz,
  revoked_at   timestamptz
);
GRANT SELECT, INSERT, UPDATE ON api_keys TO riwaq_admin_app;

-- +goose Down
DROP TABLE api_keys;

-- +goose Up
-- Networks an administrator trusts (roles can require one) and addresses that may not open Admin at all.
CREATE TABLE networks (
  id        uuid PRIMARY KEY DEFAULT uuidv7(),
  kind      text NOT NULL CHECK (kind IN ('trusted','blocked')),
  name      text NOT NULL DEFAULT '', -- for a blocked address: an optional note
  cidr      cidr NOT NULL,
  enabled   boolean NOT NULL DEFAULT true,
  added_by  uuid REFERENCES users ON DELETE SET NULL,
  added_at  timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT networks_once UNIQUE (kind, cidr),
  CHECK (kind = 'trusted' OR enabled),
  CHECK (kind = 'blocked' OR name <> '')
);
GRANT SELECT, INSERT, UPDATE, DELETE ON networks TO riwaq_admin_app;

-- Networks that were stored as one setting move into the table.
INSERT INTO networks (kind, name, cidr)
SELECT 'trusted', v #>> '{}', (v #>> '{}')::cidr FROM settings s, jsonb_array_elements(s.value) v WHERE s.key = 'trusted_networks'
ON CONFLICT DO NOTHING;
DELETE FROM settings WHERE key = 'trusted_networks';

-- +goose Down
DROP TABLE networks;

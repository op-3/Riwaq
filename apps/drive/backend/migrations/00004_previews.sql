-- +goose Up
-- riwaq:reversible
-- Previews of office documents: each version converted once to PDF by the converter, kept in the store beside the
-- version and removed with it. A new version has no preview until it is asked for.
CREATE TABLE previews (
  version_id uuid PRIMARY KEY REFERENCES versions ON DELETE CASCADE,
  state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'working', 'ready', 'failed')),
  object_key text UNIQUE CHECK (object_key ~ '^objects/[0-9a-f-]{36}$'),
  size bigint CHECK (size >= 0),
  reason text NOT NULL DEFAULT '', -- why it failed: too_large, unsupported, timeout, failed
  attempts int NOT NULL DEFAULT 0,
  updated_at timestamptz NOT NULL DEFAULT now(),
  CHECK ((state = 'ready') = (object_key IS NOT NULL))
);
CREATE INDEX previews_waiting ON previews (updated_at) WHERE state IN ('pending', 'working');

-- Whatever removes a preview, its version going included, queues its contents for removal from the store.
-- +goose StatementBegin
CREATE FUNCTION preview_gone() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.object_key IS NOT NULL THEN
    INSERT INTO object_trash (object_key, storage_upload) VALUES (OLD.object_key, '') ON CONFLICT (object_key) DO NOTHING;
  END IF;
  RETURN OLD;
END $$;
-- +goose StatementEnd
CREATE TRIGGER preview_gone AFTER DELETE ON previews FOR EACH ROW EXECUTE FUNCTION preview_gone();

GRANT SELECT, INSERT, UPDATE, DELETE ON previews TO riwaq_drive_app;

-- +goose Down
DROP TABLE previews;
DROP FUNCTION preview_gone();

-- +goose Up
-- Events for the organization's audit log, kept until Admin has them. Written in the same transaction as the change,
-- so none is lost; sent in order and deleted once Admin confirms. Each has its own ID, so sending one twice is harmless.
CREATE TABLE audit_outbox (
  id uuid PRIMARY KEY DEFAULT uuidv7(),
  at timestamptz NOT NULL DEFAULT now(),
  actor_id uuid,          -- none: Drive itself, or a visitor by link
  action text NOT NULL,   -- such as drive.share
  space_id uuid,
  item_id uuid,
  name text NOT NULL DEFAULT '',
  data jsonb NOT NULL DEFAULT '{}'
);

-- What the organization keeps track of from a file's activity: sharing, links, deletion, restoring, versions and
-- access requests. Creating, renaming, moving and copying stay in the file's own activity.
-- +goose StatementBegin
CREATE FUNCTION activity_audit() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.action IN ('shared', 'unshared', 'link_set', 'link_removed', 'opened_by_link', 'given_away', 'trash', 'restore', 'delete',
                    'version_restored', 'version_removed', 'access_approved', 'access_denied') THEN
    INSERT INTO audit_outbox (at, actor_id, action, space_id, item_id, name, data)
    VALUES (NEW.at, NEW.actor_id, 'drive.' || NEW.action, NEW.space_id, NEW.item_id, NEW.name, NEW.data);
  END IF;
  RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER activity_audit AFTER INSERT ON activity FOR EACH ROW EXECUTE FUNCTION activity_audit();

-- How much is stored, once a day, for the growth shown in Admin. Kept from the day this version first ran.
CREATE TABLE usage_days (
  day date PRIMARY KEY,
  bytes bigint NOT NULL,
  files bigint NOT NULL
);

GRANT SELECT, INSERT, DELETE ON audit_outbox TO riwaq_drive_app;
GRANT SELECT, INSERT, UPDATE ON usage_days TO riwaq_drive_app;

-- +goose Down
DROP TABLE usage_days;
DROP TRIGGER activity_audit ON activity;
DROP FUNCTION activity_audit();
DROP TABLE audit_outbox;

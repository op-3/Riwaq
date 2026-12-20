-- +goose Up
-- What administrators are told about. A row is the event itself; who sees it follows from their permissions when
-- they look, so somebody who loses the right also stops seeing it.
CREATE TABLE notifications (
  id         uuid PRIMARY KEY DEFAULT uuidv7(),
  topic      text NOT NULL CHECK (topic IN ('security')),
  kind       text NOT NULL CHECK (kind IN ('failed_signins','account_locked')),
  ref        text NOT NULL, -- what it is about; with kind it makes raising it twice impossible
  data       jsonb NOT NULL DEFAULT '{}',
  shown      boolean NOT NULL DEFAULT true, -- false when "In Riwaq" was off for the topic at the time
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (kind, ref)
);
CREATE INDEX notifications_latest ON notifications (created_at DESC, id);

-- "Mark all read" moves this forward.
CREATE TABLE notification_reads (
  user_id    uuid PRIMARY KEY REFERENCES users ON DELETE CASCADE,
  read_until timestamptz NOT NULL
);

-- Email that Riwaq sends itself. Invitations and password links are sent by the sign-in service and are not here.
CREATE TABLE mail_deliveries (
  id              uuid PRIMARY KEY DEFAULT uuidv7(),
  notification_id uuid REFERENCES notifications ON DELETE SET NULL,
  kind            text NOT NULL,
  to_user         uuid REFERENCES users ON DELETE SET NULL,
  to_address      text NOT NULL, -- as it was when the message was written
  lang            text NOT NULL CHECK (lang IN ('en','ar')),
  subject         text NOT NULL,
  body            text NOT NULL,
  state           text NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting','sent','failed')),
  attempts        integer NOT NULL DEFAULT 0,
  run_after       timestamptz NOT NULL DEFAULT now(),
  last_error      text NOT NULL DEFAULT '', -- a code such as mail_unreachable, never the server's own words
  created_at      timestamptz NOT NULL DEFAULT now(),
  sent_at         timestamptz
);
CREATE INDEX mail_deliveries_due ON mail_deliveries (run_after) WHERE state = 'waiting';
CREATE INDEX mail_deliveries_list ON mail_deliveries (created_at DESC, id);

GRANT SELECT, INSERT, DELETE ON notifications TO riwaq_admin_app;
GRANT SELECT, INSERT, UPDATE ON notification_reads TO riwaq_admin_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON mail_deliveries TO riwaq_admin_app;

-- +goose Down
DROP TABLE mail_deliveries, notification_reads, notifications;

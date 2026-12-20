-- +goose Up
-- Things an administrator should look at. Riwaq raises them from what it records itself; today that is repeated
-- failed sign-ins on one account.
CREATE TABLE security_alerts (
  id        uuid PRIMARY KEY DEFAULT uuidv7(),
  kind      text NOT NULL CHECK (kind IN ('failed_signins')),
  level     text NOT NULL CHECK (level IN ('high','medium','low')),
  user_id   uuid NOT NULL REFERENCES users ON DELETE CASCADE,
  ip        text NOT NULL DEFAULT '', -- where the latest attempt came from
  count     integer NOT NULL,
  locked    boolean NOT NULL DEFAULT false, -- the sign-in service locked the account during it
  first_at  timestamptz NOT NULL,
  last_at   timestamptz NOT NULL,
  closed_at timestamptz,
  closed_by uuid REFERENCES users ON DELETE SET NULL
);
CREATE UNIQUE INDEX security_alerts_open ON security_alerts (kind, user_id) WHERE closed_at IS NULL; -- one open alert per account
CREATE INDEX security_alerts_list ON security_alerts (last_at DESC, id);
GRANT SELECT, INSERT, UPDATE ON security_alerts TO riwaq_admin_app;

-- +goose Down
DROP TABLE security_alerts;

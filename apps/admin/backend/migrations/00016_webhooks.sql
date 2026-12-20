-- +goose Up
-- A webhook is an address that Riwaq posts to when something happens. The secret signs each post, so it has to be
-- readable again: it is stored sealed, never in the clear.
CREATE TABLE webhooks (
  id         uuid PRIMARY KEY DEFAULT uuidv7(),
  name       text NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
  url        text NOT NULL CHECK (length(url) <= 500),
  secret     bytea NOT NULL,
  events     text[] NOT NULL,
  enabled    boolean NOT NULL DEFAULT true,
  created_by uuid REFERENCES users(id) ON DELETE SET NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE webhook_deliveries (
  id         uuid PRIMARY KEY DEFAULT uuidv7(),
  webhook_id uuid NOT NULL REFERENCES webhooks(id) ON DELETE CASCADE,
  event      text NOT NULL,
  body       text NOT NULL,                 -- exactly what is posted, so a retry sends the same bytes
  state      text NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting','sent','failed')),
  attempts   integer NOT NULL DEFAULT 0,
  run_after  timestamptz NOT NULL DEFAULT now(),
  status     integer,                       -- the last HTTP status, when the other side answered
  ms         integer,                       -- how long the last attempt took
  last_error text NOT NULL DEFAULT '',      -- a code of ours, never the other side's words
  created_at timestamptz NOT NULL DEFAULT now(),
  done_at    timestamptz
);
CREATE INDEX webhook_deliveries_due ON webhook_deliveries (run_after) WHERE state = 'waiting';
CREATE INDEX webhook_deliveries_recent ON webhook_deliveries (webhook_id, created_at DESC);

GRANT SELECT, INSERT, UPDATE, DELETE ON webhooks, webhook_deliveries TO riwaq_admin_app;

-- +goose Down
DROP TABLE webhook_deliveries;
DROP TABLE webhooks;

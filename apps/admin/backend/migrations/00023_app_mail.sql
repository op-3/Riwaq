-- +goose Up
-- riwaq:reversible
-- Email that products hand to Admin to send (Meet's invitations): with an HTML part and a calendar invitation, and
-- a reference from the product so that a message handed over twice is sent once.
ALTER TABLE mail_deliveries
  ADD COLUMN app text NOT NULL DEFAULT '',
  ADD COLUMN ref uuid,
  ADD COLUMN html text NOT NULL DEFAULT '',
  ADD COLUMN calendar text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX mail_deliveries_ref ON mail_deliveries (app, ref) WHERE ref IS NOT NULL;
CREATE INDEX mail_deliveries_app_recent ON mail_deliveries (app, created_at) WHERE app <> '';

-- +goose Down
DROP INDEX mail_deliveries_app_recent;
DROP INDEX mail_deliveries_ref;
ALTER TABLE mail_deliveries DROP COLUMN calendar, DROP COLUMN html, DROP COLUMN ref, DROP COLUMN app;

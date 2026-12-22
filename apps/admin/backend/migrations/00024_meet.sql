-- +goose Up
-- riwaq:reversible
-- Riwaq Meet in Admin: its permission area, and supervised viewing of meetings. "meet" is running Meet: its rules,
-- servers, running meetings and recordings. "meet_watch" is watching and hearing a meeting. No administrator has it,
-- not even a super administrator: only the supervisor role does, which people are given by name.
ALTER TABLE role_permissions DROP CONSTRAINT role_permissions_area_check, ADD CONSTRAINT role_permissions_area_check
  CHECK (area IN ('organization','people','groups','roles','signin','apps','drive','meet','meet_watch','monitoring','logs','audit','updates','agent','backup','security','settings'));
INSERT INTO role_permissions (role_id, area, action, scope)
SELECT r.id, 'meet', x, 'all' FROM roles r, unnest(ARRAY['view','change','create','delete']) x WHERE r.key = 'super_admin';
INSERT INTO roles (key, name, require_fresh_signin) VALUES ('meet_supervisor', 'Meeting supervisor', true);
INSERT INTO role_permissions (role_id, area, action, scope)
SELECT r.id, x.area, x.action, 'all' FROM roles r, (VALUES ('meet', 'view'), ('meet_watch', 'create')) x(area, action) WHERE r.key = 'meet_supervisor';

-- Every request to watch a meeting, what a second supervisor decided, and when it was used. Never deleted by the app.
CREATE TABLE meet_watches (
  id             uuid PRIMARY KEY DEFAULT uuidv7(),
  meeting_id     uuid NOT NULL,
  title          text NOT NULL,
  organizer      text NOT NULL DEFAULT '',
  requested_by   uuid NOT NULL,
  requested_name text NOT NULL,
  reason         text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
  minutes        smallint NOT NULL CHECK (minutes BETWEEN 5 AND 240),
  state          text NOT NULL DEFAULT 'requested' CHECK (state IN ('requested','approved','denied','cancelled','watching','ended')),
  decided_by     uuid,
  decided_name   text NOT NULL DEFAULT '',
  decision       text NOT NULL DEFAULT '', -- why it was denied
  created_at     timestamptz NOT NULL DEFAULT now(),
  decided_at     timestamptz,
  started_at     timestamptz,
  ended_at       timestamptz,
  CHECK (decided_by IS DISTINCT FROM requested_by),
  CHECK (state NOT IN ('approved','watching') OR decided_by IS NOT NULL)
);
CREATE INDEX meet_watches_latest ON meet_watches (created_at DESC);
CREATE UNIQUE INDEX meet_watches_open ON meet_watches (requested_by) WHERE state IN ('requested','approved','watching');
GRANT SELECT, INSERT, UPDATE ON meet_watches TO riwaq_admin_app;

-- +goose Down
DROP TABLE meet_watches;
DELETE FROM role_assignments WHERE role_id IN (SELECT id FROM roles WHERE key = 'meet_supervisor');
DELETE FROM roles WHERE key = 'meet_supervisor';
DELETE FROM role_permissions WHERE area IN ('meet','meet_watch');
ALTER TABLE role_permissions DROP CONSTRAINT role_permissions_area_check, ADD CONSTRAINT role_permissions_area_check
  CHECK (area IN ('organization','people','groups','roles','signin','apps','drive','monitoring','logs','audit','updates','agent','backup','security','settings'));

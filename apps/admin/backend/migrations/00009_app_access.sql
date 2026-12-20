-- +goose Up
-- A group's row can be switched off without losing it. A person's row is that person's own setting: allowed
-- (optionally until a time) or blocked. It wins over what their groups say.
ALTER TABLE app_access
  ADD COLUMN allow boolean NOT NULL DEFAULT true,
  ADD COLUMN until timestamptz,
  ADD COLUMN updated_by uuid REFERENCES users ON DELETE SET NULL,
  ADD COLUMN updated_at timestamptz NOT NULL DEFAULT now(),
  ADD CONSTRAINT app_access_until CHECK (until IS NULL OR (user_id IS NOT NULL AND allow));

-- Who can open an app right now, whatever its state. Core services have no list.
-- A personal setting whose time has passed counts for nothing, and the groups decide again.
-- Someone who is invited counts: their first sign-in may well be to this app.
-- Group membership is worked out once for all people, not once per person.
CREATE VIEW app_people AS
SELECT a.id AS app_id, u.id AS user_id
FROM apps a
JOIN users u ON u.status IN ('active', 'invited')
LEFT JOIN app_access own ON own.app_id = a.id AND own.user_id = u.id AND (own.until IS NULL OR own.until > now())
LEFT JOIN (
  SELECT DISTINCT g.app_id, m.user_id FROM app_access g JOIN effective_group_members m ON m.group_id = g.group_id WHERE g.allow
) through_group ON through_group.app_id = a.id AND through_group.user_id = u.id
WHERE NOT a.core AND coalesce(own.allow, through_group.user_id IS NOT NULL);

GRANT SELECT ON app_people TO riwaq_admin_app;

-- +goose Down
DROP VIEW app_people;
ALTER TABLE app_access DROP CONSTRAINT app_access_until, DROP COLUMN allow, DROP COLUMN until, DROP COLUMN updated_by, DROP COLUMN updated_at;

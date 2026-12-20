-- +goose Up
-- Copied from Keycloak, so that coverage and history can be searched without asking it about every person.
ALTER TABLE users ADD COLUMN two_step text[] NOT NULL DEFAULT '{}', -- otp, webauthn, webauthn-passwordless, recovery-authn-codes
  ADD COLUMN two_step_asked text NOT NULL DEFAULT '';               -- the setup that Keycloak was told to ask for
ALTER TABLE identity_jobs DROP CONSTRAINT identity_jobs_kind_check;
ALTER TABLE identity_jobs ADD CONSTRAINT identity_jobs_kind_check CHECK (kind IN ('sync_user','delete_user','end_sessions','send_invitation','two_step'));

-- Which setup each person should be asked for now, or '' for none. who is everyone, administrators or no_one;
-- a second step counts only while its method is switched on.
-- +goose StatementBegin
CREATE FUNCTION two_step_wanted(who text, methods text[], ask text, one uuid) RETURNS TABLE (user_id uuid, action text) LANGUAGE sql STABLE AS $$
  SELECT u.id, CASE WHEN u.status IN ('active','invited') AND NOT u.two_step && methods AND (who = 'everyone' OR (who = 'administrators' AND EXISTS (
      SELECT 1 FROM role_assignments ra WHERE (ra.ends_at IS NULL OR ra.ends_at > now())
        AND (ra.user_id = u.id OR ra.group_id IN (SELECT m.group_id FROM effective_group_members m WHERE m.user_id = u.id))))) THEN ask ELSE '' END
  FROM users u WHERE one IS NULL OR u.id = one
$$;
-- +goose StatementEnd

CREATE TABLE signin_events (
  id         text PRIMARY KEY, -- Keycloak's, so reading twice changes nothing
  at         timestamptz NOT NULL,
  user_id    uuid REFERENCES users ON DELETE SET NULL, -- empty when nobody has this address
  app        text NOT NULL,
  session_id text NOT NULL,
  ip         text NOT NULL,
  result     text NOT NULL CHECK (result IN ('ok','wrong','locked','suspended','interrupted'))
);
CREATE INDEX signin_events_at ON signin_events (at DESC, id);
CREATE INDEX signin_events_user ON signin_events (user_id, at DESC);

-- Keycloak does not say which browser a session belongs to. Each app reports it after a sign-in.
CREATE TABLE signin_devices (
  session_id text PRIMARY KEY,
  user_agent text NOT NULL,
  at         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX signin_devices_at ON signin_devices (at);

GRANT SELECT, INSERT, UPDATE, DELETE ON signin_events, signin_devices TO riwaq_admin_app;

-- +goose Down
DROP TABLE signin_devices, signin_events;
DROP FUNCTION two_step_wanted;
DELETE FROM identity_jobs WHERE kind = 'two_step';
ALTER TABLE identity_jobs DROP CONSTRAINT identity_jobs_kind_check;
ALTER TABLE identity_jobs ADD CONSTRAINT identity_jobs_kind_check CHECK (kind IN ('sync_user','delete_user','end_sessions','send_invitation'));
ALTER TABLE users DROP COLUMN two_step, DROP COLUMN two_step_asked;

-- +goose Up
-- riwaq:reversible
CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- Folds case, Arabic diacritics and letter variants so that search finds أحمد when someone types احمد.
-- +goose StatementBegin
CREATE FUNCTION riwaq_fold(t text) RETURNS text LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE
RETURN translate(
  regexp_replace(lower(normalize(t, NFKC)), '[\u0610-\u061A\u064B-\u065F\u0670\u06D6-\u06ED\u0640\u200C-\u200F]', '', 'g'),
  'أإآٱىةؤئ', 'اااايهوي');
-- +goose StatementEnd

CREATE TABLE organization (
  id             boolean PRIMARY KEY DEFAULT true CHECK (id), -- one installation, one organization
  name_en        text NOT NULL,
  name_ar        text NOT NULL,
  legal_name     text NOT NULL DEFAULT '',
  domain         text NOT NULL DEFAULT '',
  support_email  text NOT NULL DEFAULT '',
  default_lang   text NOT NULL DEFAULT 'en' CHECK (default_lang IN ('en','ar')),
  time_zone      text NOT NULL DEFAULT 'UTC',
  quota_bytes    bigint CHECK (quota_bytes > 0),
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE departments (
  id          uuid PRIMARY KEY DEFAULT uuidv7(),
  name_en     text NOT NULL CHECK (name_en <> ''),
  name_ar     text NOT NULL CHECK (name_ar <> ''),
  parent_id   uuid REFERENCES departments ON DELETE RESTRICT,
  manager_id  uuid,
  quota_bytes bigint CHECK (quota_bytes > 0),
  search      text NOT NULL GENERATED ALWAYS AS (riwaq_fold(name_en || ' ' || name_ar)) STORED,
  created_at  timestamptz NOT NULL DEFAULT now(),
  CHECK (parent_id <> id)
);
CREATE INDEX departments_parent ON departments (parent_id);
CREATE INDEX departments_search ON departments USING gin (search gin_trgm_ops);

CREATE TABLE users (
  id              uuid PRIMARY KEY DEFAULT uuidv7(),
  keycloak_id     text UNIQUE,
  email           text NOT NULL CHECK (email = lower(email)),
  first_name      text NOT NULL,
  last_name       text NOT NULL,
  job_title       text NOT NULL DEFAULT '',
  phone           text NOT NULL DEFAULT '',
  department_id   uuid REFERENCES departments ON DELETE SET NULL,
  status          text NOT NULL CHECK (status IN ('invited','active','suspended','deleted')),
  status_reason   text NOT NULL DEFAULT '',
  source          text NOT NULL DEFAULT 'local' CHECK (source IN ('local','directory')),
  lang            text CHECK (lang IN ('en','ar')),
  quota_bytes     bigint CHECK (quota_bytes > 0),
  photo_version   integer NOT NULL DEFAULT 0,
  last_sign_in_at timestamptz,
  created_at      timestamptz NOT NULL DEFAULT now(),
  updated_at      timestamptz NOT NULL DEFAULT now(),
  deleted_at      timestamptz,
  search          text NOT NULL GENERATED ALWAYS AS (riwaq_fold(first_name || ' ' || last_name || ' ' || email)) STORED,
  CHECK ((status = 'deleted') = (deleted_at IS NOT NULL))
);
-- A deleted account keeps its address for the 30 days in which it can be restored.
CREATE UNIQUE INDEX users_email ON users (email);
CREATE INDEX users_department ON users (department_id);
CREATE INDEX users_list ON users (last_name, first_name, id) WHERE status <> 'deleted';
CREATE INDEX users_search ON users USING gin (search gin_trgm_ops);
ALTER TABLE departments ADD FOREIGN KEY (manager_id) REFERENCES users ON DELETE SET NULL;
CREATE INDEX departments_manager ON departments (manager_id);

CREATE TABLE user_photos (
  user_id uuid PRIMARY KEY REFERENCES users ON DELETE CASCADE,
  mime    text NOT NULL CHECK (mime IN ('image/png','image/jpeg','image/webp')),
  data    bytea NOT NULL CHECK (octet_length(data) <= 1048576)
);

CREATE TABLE groups (
  id                 uuid PRIMARY KEY DEFAULT uuidv7(),
  name               text NOT NULL CHECK (name <> ''),
  description        text NOT NULL DEFAULT '',
  kind               text NOT NULL DEFAULT 'manual' CHECK (kind IN ('everyone','manual','department')),
  department_id      uuid REFERENCES departments ON DELETE RESTRICT, -- the rule for kind = department, otherwise only a label
  parent_id          uuid REFERENCES groups ON DELETE SET NULL,      -- members also count as members of the parent
  quota_bytes        bigint CHECK (quota_bytes > 0),                 -- per person
  can_request_more   boolean NOT NULL DEFAULT false,
  search             text NOT NULL GENERATED ALWAYS AS (riwaq_fold(name || ' ' || description)) STORED,
  created_at         timestamptz NOT NULL DEFAULT now(),
  CHECK (parent_id <> id),
  CHECK (kind <> 'department' OR department_id IS NOT NULL)
);
CREATE UNIQUE INDEX groups_name ON groups (riwaq_fold(name));
CREATE UNIQUE INDEX groups_everyone ON groups (kind) WHERE kind = 'everyone';
CREATE INDEX groups_department ON groups (department_id);
CREATE INDEX groups_parent ON groups (parent_id);

CREATE TABLE group_members (
  group_id uuid NOT NULL REFERENCES groups ON DELETE CASCADE,
  user_id  uuid NOT NULL REFERENCES users ON DELETE CASCADE,
  role     text NOT NULL DEFAULT 'member' CHECK (role IN ('member','manager')),
  added_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (group_id, user_id)
);
CREATE INDEX group_members_user ON group_members (user_id);

-- Everyone who counts as a member: chosen by hand, by rule, or through a child group.
-- UNION (not UNION ALL) also ends the walk if a cycle ever got in.
CREATE VIEW effective_group_members AS
WITH RECURSIVE direct AS (
  SELECT g.id AS group_id, m.user_id FROM groups g JOIN group_members m ON m.group_id = g.id JOIN users u ON u.id = m.user_id AND u.status <> 'deleted'
  UNION
  SELECT g.id, u.id FROM groups g JOIN users u ON u.status <> 'deleted'
   AND (g.kind = 'everyone' OR (g.kind = 'department' AND u.department_id = g.department_id))
), up AS (
  SELECT group_id, user_id FROM direct
  UNION
  SELECT g.parent_id, up.user_id FROM up JOIN groups g ON g.id = up.group_id WHERE g.parent_id IS NOT NULL
)
SELECT group_id, user_id FROM up;

CREATE TABLE roles (
  id                   uuid PRIMARY KEY DEFAULT uuidv7(),
  key                  text UNIQUE, -- set for the built-in roles, whose texts are translated
  name                 text NOT NULL CHECK (name <> ''),
  require_fresh_signin boolean NOT NULL DEFAULT false,
  trusted_network_only boolean NOT NULL DEFAULT false,
  created_at           timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE role_permissions (
  role_id uuid NOT NULL REFERENCES roles ON DELETE CASCADE,
  area    text NOT NULL CHECK (area IN ('organization','people','groups','roles','signin','apps','drive','monitoring','logs','audit','updates','agent','backup','security','settings')),
  action  text NOT NULL CHECK (action IN ('view','change','create','delete')),
  scope   text NOT NULL CHECK (scope IN ('department','all')),
  PRIMARY KEY (role_id, area, action)
);

CREATE TABLE role_assignments (
  id            uuid PRIMARY KEY DEFAULT uuidv7(),
  role_id       uuid NOT NULL REFERENCES roles ON DELETE RESTRICT,
  user_id       uuid REFERENCES users ON DELETE CASCADE,
  group_id      uuid REFERENCES groups ON DELETE CASCADE,
  department_id uuid REFERENCES departments ON DELETE RESTRICT, -- limits the whole assignment
  ends_at       timestamptz,
  reason        text NOT NULL DEFAULT '',
  assigned_by   uuid REFERENCES users ON DELETE SET NULL,
  created_at    timestamptz NOT NULL DEFAULT now(),
  last_used_at  timestamptz,
  CHECK (num_nonnulls(user_id, group_id) = 1)
);
CREATE UNIQUE INDEX role_assignments_once ON role_assignments (role_id, user_id, group_id, department_id) NULLS NOT DISTINCT;
CREATE INDEX role_assignments_user ON role_assignments (user_id);
CREATE INDEX role_assignments_group ON role_assignments (group_id);
CREATE INDEX role_assignments_department ON role_assignments (department_id);

CREATE TABLE apps (
  id          text PRIMARY KEY CHECK (id ~ '^[a-z][a-z0-9-]{1,30}$'),
  version     text NOT NULL,
  manifest    jsonb NOT NULL,
  state       text NOT NULL DEFAULT 'on' CHECK (state IN ('on','off','maintenance')),
  core        boolean NOT NULL DEFAULT false,
  installed_at timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE app_access (
  id         uuid PRIMARY KEY DEFAULT uuidv7(),
  app_id     text NOT NULL REFERENCES apps ON DELETE CASCADE,
  user_id    uuid REFERENCES users ON DELETE CASCADE,
  group_id   uuid REFERENCES groups ON DELETE CASCADE,
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK (num_nonnulls(user_id, group_id) = 1)
);
CREATE UNIQUE INDEX app_access_once ON app_access (app_id, user_id, group_id) NULLS NOT DISTINCT;
CREATE INDEX app_access_user ON app_access (user_id);
CREATE INDEX app_access_group ON app_access (group_id);

CREATE TABLE invitations (
  id          uuid PRIMARY KEY DEFAULT uuidv7(),
  user_id     uuid NOT NULL REFERENCES users ON DELETE CASCADE,
  token_hash  bytea NOT NULL UNIQUE,
  invited_by  uuid REFERENCES users ON DELETE SET NULL,
  expires_at  timestamptz NOT NULL,
  accepted_at timestamptz,
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX invitations_user ON invitations (user_id);

-- Work that must reach Keycloak. Written in the same transaction as the change it belongs to.
CREATE TABLE identity_jobs (
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  kind       text NOT NULL CHECK (kind IN ('sync_user','delete_user','end_sessions')),
  user_id    uuid NOT NULL,
  payload    jsonb NOT NULL DEFAULT '{}',
  attempts   integer NOT NULL DEFAULT 0,
  run_after  timestamptz NOT NULL DEFAULT now(),
  last_error text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  done_at    timestamptz
);
CREATE INDEX identity_jobs_due ON identity_jobs (run_after) WHERE done_at IS NULL;
CREATE INDEX identity_jobs_user ON identity_jobs (user_id);

CREATE TABLE settings (
  key        text PRIMARY KEY,
  value      jsonb NOT NULL,
  sealed     bytea, -- the secret part, encrypted, never returned by the API
  version    integer NOT NULL DEFAULT 1,
  updated_by uuid REFERENCES users ON DELETE SET NULL,
  updated_at timestamptz NOT NULL DEFAULT now()
);

-- Feed for the other products. Readers stop before the oldest running transaction, so a slow
-- commit can never be skipped.
CREATE TABLE directory_changes (
  seq    bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  tx     xid8 NOT NULL DEFAULT pg_current_xact_id(),
  entity text NOT NULL CHECK (entity IN ('user','group','membership','department','app','access','organization')),
  id     text NOT NULL,
  at     timestamptz NOT NULL DEFAULT now()
);

-- +goose StatementBegin
CREATE FUNCTION note_change() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE r jsonb := to_jsonb(coalesce(NEW, OLD));
BEGIN
  -- A sign-in time is not a directory change.
  IF TG_TABLE_NAME = 'users' AND TG_OP = 'UPDATE' AND to_jsonb(NEW) - 'last_sign_in_at' = to_jsonb(OLD) - 'last_sign_in_at' THEN RETURN NULL; END IF;
  INSERT INTO directory_changes (entity, id) VALUES (TG_ARGV[0], coalesce(r ->> TG_ARGV[1], ''));
  PERFORM pg_notify('directory', '');
  RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER note AFTER INSERT OR UPDATE OR DELETE ON users FOR EACH ROW EXECUTE FUNCTION note_change('user', 'id');
CREATE TRIGGER note AFTER INSERT OR UPDATE OR DELETE ON groups FOR EACH ROW EXECUTE FUNCTION note_change('group', 'id');
CREATE TRIGGER note AFTER INSERT OR UPDATE OR DELETE ON group_members FOR EACH ROW EXECUTE FUNCTION note_change('membership', 'group_id');
CREATE TRIGGER note AFTER INSERT OR UPDATE OR DELETE ON departments FOR EACH ROW EXECUTE FUNCTION note_change('department', 'id');
CREATE TRIGGER note AFTER INSERT OR UPDATE OR DELETE ON apps FOR EACH ROW EXECUTE FUNCTION note_change('app', 'id');
CREATE TRIGGER note AFTER INSERT OR UPDATE OR DELETE ON app_access FOR EACH ROW EXECUTE FUNCTION note_change('access', 'app_id');
CREATE TRIGGER note AFTER INSERT OR UPDATE ON organization FOR EACH ROW EXECUTE FUNCTION note_change('organization', 'id');

CREATE TABLE audit_events (
  id            uuid PRIMARY KEY DEFAULT uuidv7(),
  at            timestamptz NOT NULL DEFAULT now(),
  app           text NOT NULL,
  actor_id      uuid,          -- no foreign key: history outlives accounts
  actor_name    text NOT NULL,
  action        text NOT NULL, -- such as user.suspend
  resource_type text NOT NULL DEFAULT '',
  resource_id   text NOT NULL DEFAULT '',
  resource_name text NOT NULL DEFAULT '',
  outcome       text NOT NULL CHECK (outcome IN ('ok','denied','failed')),
  ip            inet,
  request_id    text NOT NULL DEFAULT '',
  before        jsonb,
  after         jsonb,
  context       jsonb NOT NULL DEFAULT '{}'
);
CREATE INDEX audit_events_at ON audit_events (at DESC, id DESC);
CREATE INDEX audit_events_actor ON audit_events (actor_id, at DESC);
CREATE INDEX audit_events_resource ON audit_events (resource_type, resource_id, at DESC);
CREATE INDEX audit_events_action ON audit_events (action, at DESC);

-- The only way to remove audit rows. Runs as the owner, and refuses anything younger than 90 days.
-- +goose StatementBegin
CREATE FUNCTION purge_audit(keep interval) RETURNS bigint LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, public AS $$
DECLARE n bigint;
BEGIN
  IF keep < interval '90 days' THEN RAISE EXCEPTION 'audit records are kept for at least 90 days'; END IF;
  DELETE FROM audit_events WHERE at < now() - keep;
  GET DIAGNOSTICS n = ROW_COUNT;
  RETURN n;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION purge_audit FROM PUBLIC;

-- Built-in roles.
INSERT INTO roles (key, name, require_fresh_signin) VALUES
  ('super_admin', 'Super administrator', true), ('user_admin', 'User administrator', false),
  ('security_admin', 'Security administrator', true), ('auditor', 'Auditor', false);
INSERT INTO role_permissions (role_id, area, action, scope)
SELECT r.id, a, x, 'all' FROM roles r,
  unnest(ARRAY['organization','people','groups','roles','signin','apps','drive','monitoring','logs','audit','updates','agent','backup','security','settings']) a,
  unnest(ARRAY['view','change','create','delete']) x
WHERE r.key = 'super_admin'
   OR (r.key = 'user_admin' AND (a IN ('people','groups') OR (a IN ('organization','apps','roles') AND x = 'view')))
   OR (r.key = 'security_admin' AND (a IN ('signin','security') OR (a IN ('people','groups','roles','audit','logs','monitoring') AND x = 'view')))
   OR (r.key = 'auditor' AND a IN ('audit','logs') AND x = 'view');
INSERT INTO groups (name, description, kind) VALUES ('All staff', '', 'everyone');

-- The application role. It is created by infrastructure with a password; here it only gets rights.
GRANT USAGE ON SCHEMA public TO riwaq_admin_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO riwaq_admin_app;
REVOKE UPDATE, DELETE ON audit_events FROM riwaq_admin_app;
REVOKE INSERT, UPDATE, DELETE ON goose_db_version FROM riwaq_admin_app;
GRANT USAGE ON ALL SEQUENCES IN SCHEMA public TO riwaq_admin_app;
GRANT EXECUTE ON FUNCTION purge_audit TO riwaq_admin_app;

-- +goose Down
DROP TABLE audit_events, directory_changes, settings, identity_jobs, invitations, app_access, apps, role_assignments, role_permissions, roles CASCADE;
DROP VIEW effective_group_members;
DROP TABLE group_members, groups, user_photos, users, departments, organization CASCADE;
DROP FUNCTION purge_audit, note_change, riwaq_fold;

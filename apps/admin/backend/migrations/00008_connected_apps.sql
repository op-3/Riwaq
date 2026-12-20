-- +goose Up
-- Other systems that let people sign in with their Riwaq account. The row is what an administrator chose; Keycloak is
-- configured from it and holds the secret, which is never stored here.
CREATE TABLE connected_apps (
  id               uuid PRIMARY KEY DEFAULT uuidv7(),
  key              text NOT NULL UNIQUE,   -- names the app's scope, role and rules in Keycloak; never changes
  keycloak_id      text UNIQUE,            -- Keycloak's ID of the client
  name             text NOT NULL CHECK (name <> ''),
  kind             text NOT NULL CHECK (kind IN ('oidc','oauth','saml')),
  client_id        text NOT NULL UNIQUE,   -- what the app calls itself: chosen by Riwaq, or the SAML entity ID
  enabled          boolean NOT NULL DEFAULT true,
  public           boolean NOT NULL DEFAULT false,
  redirect_urls    text[]  NOT NULL DEFAULT '{}',
  token_minutes    integer NOT NULL DEFAULT 0 CHECK (token_minutes >= 0),
  keep_minutes     integer NOT NULL DEFAULT 0 CHECK (keep_minutes >= 0),
  reply_url        text NOT NULL DEFAULT '',
  name_id          text NOT NULL DEFAULT 'email' CHECK (name_id IN ('email','persistent')),
  certificate      text NOT NULL DEFAULT '',
  encrypt          boolean NOT NULL DEFAULT false,
  encrypt_with     text NOT NULL DEFAULT '',
  sign_out_url     text NOT NULL DEFAULT '',
  share_profile    boolean NOT NULL DEFAULT true,
  share_department boolean NOT NULL DEFAULT false,
  share_groups     boolean NOT NULL DEFAULT false,
  share_phone      boolean NOT NULL DEFAULT false,
  who              text NOT NULL DEFAULT 'everyone' CHECK (who IN ('everyone','group','no_one')),
  group_id         uuid REFERENCES groups ON DELETE RESTRICT,
  second_step      boolean NOT NULL DEFAULT false,
  secret_at        timestamptz,            -- when the secret was last replaced
  updated_by       uuid REFERENCES users ON DELETE SET NULL,
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now(),
  CHECK ((who = 'group') = (group_id IS NOT NULL))
);
CREATE UNIQUE INDEX connected_apps_name ON connected_apps (lower(name));
CREATE INDEX connected_apps_group ON connected_apps (group_id);

-- Keycloak decides who gets into an app and tells apps which groups a person is in, so it needs a copy of the groups
-- that matter for that: the ones an app is limited to, and all of them once any app is told about groups.
-- The group that holds everyone is never copied.
CREATE VIEW groups_to_mirror AS
SELECT g.id, g.name FROM groups g
WHERE g.kind <> 'everyone'
  AND (EXISTS (SELECT 1 FROM connected_apps a WHERE a.share_groups) OR EXISTS (SELECT 1 FROM connected_apps a WHERE a.group_id = g.id));

-- What Keycloak has been given. No foreign keys: a row must outlive its group until the copy is removed.
CREATE TABLE mirrored_groups (
  group_id    uuid PRIMARY KEY,
  keycloak_id text NOT NULL,
  name        text NOT NULL
);
CREATE TABLE mirrored_members (
  group_id      uuid NOT NULL,
  user_id       uuid NOT NULL,
  keycloak_user text NOT NULL,
  PRIMARY KEY (group_id, user_id)
);

GRANT SELECT, INSERT, UPDATE, DELETE ON connected_apps, mirrored_groups, mirrored_members TO riwaq_admin_app;
GRANT SELECT ON groups_to_mirror TO riwaq_admin_app;

-- +goose Down
DROP VIEW groups_to_mirror;
DROP TABLE mirrored_members, mirrored_groups, connected_apps;

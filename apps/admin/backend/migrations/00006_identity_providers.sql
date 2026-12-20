-- +goose Up
-- Other organizations' sign-in services (OpenID Connect, SAML 2.0). Keycloak holds the configuration and the secret,
-- and knows who is linked. Admin keeps the name, and what the latest sign-ins through the provider showed.
CREATE TABLE identity_providers (
  id            uuid PRIMARY KEY DEFAULT uuidv7(),
  alias         text NOT NULL UNIQUE,   -- Keycloak's name for it, part of the addresses given to the provider
  name          text NOT NULL CHECK (name <> ''),
  kind          text NOT NULL CHECK (kind IN ('oidc','saml')),
  host          text NOT NULL,          -- where people are sent, for display
  enabled       boolean NOT NULL DEFAULT false,
  second_step   boolean NOT NULL DEFAULT true,
  last_ok_at    timestamptz,            -- the latest sign-in that came back from the provider and was accepted
  last_error_at timestamptz,            -- the latest answer from the provider that was refused
  last_error    text NOT NULL DEFAULT '',
  updated_by    uuid REFERENCES users ON DELETE SET NULL,
  created_at    timestamptz NOT NULL DEFAULT now(),
  updated_at    timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX identity_providers_name ON identity_providers (lower(name));

GRANT SELECT, INSERT, UPDATE, DELETE ON identity_providers TO riwaq_admin_app;

-- +goose Down
DROP TABLE identity_providers;

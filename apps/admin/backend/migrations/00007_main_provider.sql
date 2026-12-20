-- +goose Up
-- One provider can be the main way to sign in: the sign-in page then offers it first.
ALTER TABLE identity_providers ADD COLUMN main boolean NOT NULL DEFAULT false, ADD CHECK (enabled OR NOT main);
CREATE UNIQUE INDEX identity_providers_main ON identity_providers (main) WHERE main;

-- +goose Down
DROP INDEX identity_providers_main;
ALTER TABLE identity_providers DROP COLUMN main;

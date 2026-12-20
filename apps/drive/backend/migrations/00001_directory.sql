-- +goose Up
-- riwaq:reversible
-- Drive's copy of Admin's directory (see packages/go-common/directory), read on every request.
CREATE TABLE directory_copy (entity text NOT NULL, id text NOT NULL, data jsonb NOT NULL, PRIMARY KEY (entity, id));
CREATE TABLE directory_cursor (only_row boolean PRIMARY KEY DEFAULT true CHECK (only_row), next bigint NOT NULL, read_at timestamptz NOT NULL);

GRANT USAGE ON SCHEMA public TO riwaq_drive_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON directory_copy, directory_cursor TO riwaq_drive_app;

-- +goose Down
DROP TABLE directory_cursor;
DROP TABLE directory_copy;

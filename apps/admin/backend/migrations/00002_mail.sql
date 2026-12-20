-- +goose Up
-- Keycloak creates and checks the invitation link, so Admin keeps only when it was sent and when it ends.
ALTER TABLE invitations DROP COLUMN token_hash, ADD COLUMN sent_at timestamptz;
ALTER TABLE identity_jobs DROP CONSTRAINT identity_jobs_kind_check;
ALTER TABLE identity_jobs ADD CONSTRAINT identity_jobs_kind_check CHECK (kind IN ('sync_user','delete_user','end_sessions','send_invitation'));

-- +goose Down
DELETE FROM identity_jobs WHERE kind = 'send_invitation';
ALTER TABLE identity_jobs DROP CONSTRAINT identity_jobs_kind_check;
ALTER TABLE identity_jobs ADD CONSTRAINT identity_jobs_kind_check CHECK (kind IN ('sync_user','delete_user','end_sessions'));
DELETE FROM invitations;
ALTER TABLE invitations DROP COLUMN sent_at, ADD COLUMN token_hash bytea NOT NULL UNIQUE;

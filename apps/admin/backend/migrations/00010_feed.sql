-- +goose Up
-- Each product reads the change feed with a secret of its own. Only its hash is kept.
ALTER TABLE apps ADD COLUMN feed_token_hash bytea CHECK (octet_length(feed_token_hash) = 32);
CREATE UNIQUE INDEX apps_feed_token ON apps (feed_token_hash) WHERE feed_token_hash IS NOT NULL;
-- For clearing out entries that a newer one about the same thing has replaced.
CREATE INDEX directory_changes_thing ON directory_changes (entity, id, seq);
GRANT DELETE ON directory_changes TO riwaq_admin_app;

-- +goose Down
DROP INDEX directory_changes_thing, apps_feed_token;
ALTER TABLE apps DROP COLUMN feed_token_hash;

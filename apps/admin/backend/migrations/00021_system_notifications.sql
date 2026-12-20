-- +goose Up
-- Updates and backups are told about too: a verified newer release, an update that failed or was undone, and a
-- backup or restore that failed. The ref is the version or the Agent's operation ID, so each is told once.
ALTER TABLE notifications DROP CONSTRAINT notifications_topic_check, DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications
  ADD CONSTRAINT notifications_topic_check CHECK (topic IN ('security','updates','backup')),
  ADD CONSTRAINT notifications_kind_check CHECK (kind IN ('failed_signins','account_locked',
    'update_available','update_failed','update_rolled_back','backup_failed','restore_failed'));

-- +goose Down
DELETE FROM notifications WHERE topic <> 'security';
ALTER TABLE notifications DROP CONSTRAINT notifications_topic_check, DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications
  ADD CONSTRAINT notifications_topic_check CHECK (topic IN ('security')),
  ADD CONSTRAINT notifications_kind_check CHECK (kind IN ('failed_signins','account_locked'));

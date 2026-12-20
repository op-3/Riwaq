-- +goose Up
-- Whether Admin asks GitHub for new releases. Off on an isolated network: offline packages still work.
ALTER TABLE update_settings ADD COLUMN look boolean NOT NULL DEFAULT true;
ALTER TABLE update_settings DROP CONSTRAINT update_settings_check_state_check,
  ADD CONSTRAINT update_settings_check_state_check CHECK (check_state IN ('never', 'ok', 'unconfigured', 'offline', 'rate_limited', 'failed', 'off'));

-- +goose Down
UPDATE update_settings SET check_state = 'never' WHERE check_state = 'off';
ALTER TABLE update_settings DROP CONSTRAINT update_settings_check_state_check,
  ADD CONSTRAINT update_settings_check_state_check CHECK (check_state IN ('never', 'ok', 'unconfigured', 'offline', 'rate_limited', 'failed'));
ALTER TABLE update_settings DROP COLUMN look;

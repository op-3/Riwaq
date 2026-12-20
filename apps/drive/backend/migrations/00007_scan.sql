-- +goose Up
-- Malware scanning of each version's contents, when the organization requires it.
--   none      not scanned: scanning was off when it arrived
--   pending   waiting for the scanner; locked while scanning is required
--   clean     the scanner found nothing
--   infected  the scanner found malware; quarantined: nobody can download or preview it, whatever the policy
--   failed    the scanner could not check it (too large); locked while scanning is required
ALTER TABLE versions
  ADD COLUMN scan text NOT NULL DEFAULT 'none' CHECK (scan IN ('none', 'pending', 'clean', 'infected', 'failed')),
  ADD COLUMN scan_result text NOT NULL DEFAULT '', -- what was found, or why it could not be checked
  ADD COLUMN scanned_at timestamptz,
  ADD COLUMN scan_tries int NOT NULL DEFAULT 0,
  ADD COLUMN scan_after timestamptz; -- the next try, after the scanner did not answer
CREATE INDEX versions_scan_waiting ON versions (scan_after NULLS FIRST, created_at) WHERE scan = 'pending';
CREATE INDEX versions_quarantined ON versions (scanned_at DESC) WHERE scan IN ('infected', 'failed');

-- Malware found and files that could not be checked go to the organization's audit log too. Drive's own actions
-- have no person: their actor is left empty there.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION activity_audit() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.action IN ('shared', 'unshared', 'link_set', 'link_removed', 'opened_by_link', 'given_away', 'trash', 'restore', 'delete',
                    'version_restored', 'version_removed', 'access_approved', 'access_denied', 'malware_found', 'scan_failed') THEN
    INSERT INTO audit_outbox (at, actor_id, action, space_id, item_id, name, data)
    VALUES (NEW.at, nullif(NEW.actor_id, '00000000-0000-0000-0000-000000000000'), 'drive.' || NEW.action, NEW.space_id, NEW.item_id, NEW.name, NEW.data);
  END IF;
  RETURN NULL;
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION activity_audit() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.action IN ('shared', 'unshared', 'link_set', 'link_removed', 'opened_by_link', 'given_away', 'trash', 'restore', 'delete',
                    'version_restored', 'version_removed', 'access_approved', 'access_denied') THEN
    INSERT INTO audit_outbox (at, actor_id, action, space_id, item_id, name, data)
    VALUES (NEW.at, NEW.actor_id, 'drive.' || NEW.action, NEW.space_id, NEW.item_id, NEW.name, NEW.data);
  END IF;
  RETURN NULL;
END $$;
-- +goose StatementEnd
DROP INDEX versions_quarantined;
DROP INDEX versions_scan_waiting;
ALTER TABLE versions DROP COLUMN scan_after, DROP COLUMN scan_tries, DROP COLUMN scanned_at, DROP COLUMN scan_result, DROP COLUMN scan;

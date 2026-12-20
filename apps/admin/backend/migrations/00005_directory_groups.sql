-- +goose Up
-- STARTTLS as a second way to encrypt, and groups of a directory that fill groups in Riwaq.
ALTER TABLE directories ADD COLUMN starttls boolean NOT NULL DEFAULT false,
  ADD COLUMN seen_groups text[] NOT NULL DEFAULT '{}',     -- groups that the people of the last synchronization belong to, as suggestions
  ADD COLUMN groups_refused integer NOT NULL DEFAULT 0,    -- mappings that were not applied, because the administrator who saved them may no longer fill that group
  ADD CHECK (tls OR NOT starttls);

CREATE TABLE directory_groups (
  directory_id uuid NOT NULL REFERENCES directories ON DELETE CASCADE,
  dn           text NOT NULL CHECK (dn <> ''),   -- as the administrator entered it
  dn_key       text NOT NULL,                    -- lower case without optional spaces, for comparison
  group_id     uuid NOT NULL REFERENCES groups ON DELETE CASCADE,
  PRIMARY KEY (directory_id, dn_key, group_id)
);
CREATE INDEX directory_groups_group ON directory_groups (group_id);

-- Who a directory put into a group. Only these rows are removed again when the person leaves the group in the directory.
-- After a directory is disconnected, its people stay in their groups as if added by hand.
ALTER TABLE group_members ADD COLUMN directory_id uuid REFERENCES directories ON DELETE SET NULL;
CREATE INDEX group_members_directory ON group_members (directory_id) WHERE directory_id IS NOT NULL;

GRANT SELECT, INSERT, UPDATE, DELETE ON directory_groups TO riwaq_admin_app;

-- +goose Down
ALTER TABLE group_members DROP COLUMN directory_id;
DROP TABLE directory_groups;
ALTER TABLE directories DROP COLUMN groups_refused, DROP COLUMN seen_groups, DROP COLUMN starttls;

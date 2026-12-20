-- +goose Up
-- One row: the rules Drive follows, set in Admin and sent to Drive with the organization in the directory feed.
CREATE TABLE drive_policy (
  id            boolean PRIMARY KEY DEFAULT true CHECK (id),
  outside_links boolean NOT NULL DEFAULT false,                              -- links for people outside the organization
  link_days     smallint NOT NULL DEFAULT 30 CHECK (link_days BETWEEN 0 AND 365), -- the most days a link runs; 0: no end needed
  link_password boolean NOT NULL DEFAULT false,                              -- every link for people outside needs a password
  link_download boolean NOT NULL DEFAULT true,                               -- links may let visitors download
  max_file_bytes bigint CHECK (max_file_bytes > 0),                          -- none: the server's own limit
  blocked_extensions text[] NOT NULL DEFAULT '{}' CHECK (cardinality(blocked_extensions) <= 100),
  trash_days    smallint NOT NULL DEFAULT 30 CHECK (trash_days BETWEEN 1 AND 3650),
  versions_kept smallint NOT NULL DEFAULT 50 CHECK (versions_kept BETWEEN 1 AND 1000),
  version_days  smallint NOT NULL DEFAULT 180 CHECK (version_days BETWEEN 1 AND 3650),
  scan          text NOT NULL DEFAULT 'off' CHECK (scan IN ('off', 'required')), -- required: a file opens only once found clean
  updated_at    timestamptz NOT NULL DEFAULT now(),
  updated_by    uuid
);
INSERT INTO drive_policy DEFAULT VALUES;
CREATE TRIGGER note AFTER INSERT OR UPDATE ON drive_policy FOR EACH ROW EXECUTE FUNCTION note_change('organization', 'id');
GRANT SELECT, UPDATE ON drive_policy TO riwaq_admin_app;

-- +goose Down
DROP TABLE drive_policy;

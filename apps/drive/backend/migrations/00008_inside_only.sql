-- +goose Up
-- riwaq:reversible
-- Files that may never have a link for people outside the organization, whatever its policy for links allows: Meet's
-- recordings, when the organization keeps them inside.
CREATE TABLE inside_only (
  item_id uuid PRIMARY KEY REFERENCES items (id) ON DELETE CASCADE
);
GRANT SELECT, INSERT, DELETE ON inside_only TO riwaq_drive_app;

-- +goose Down
DROP TABLE inside_only;

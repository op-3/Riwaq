-- name: DrivePolicy :one
SELECT * FROM drive_policy;

-- name: SaveDrivePolicy :one
UPDATE drive_policy SET outside_links = @outside_links, link_days = @link_days, link_password = @link_password, link_download = @link_download,
  max_file_bytes = @max_file_bytes, blocked_extensions = @blocked_extensions, trash_days = @trash_days, versions_kept = @versions_kept,
  version_days = @version_days, scan = @scan, updated_at = now(), updated_by = @updated_by
RETURNING *;

-- +goose Up
-- An item and every folder above it, nearest first: for search by place and by sharing.
-- +goose StatementBegin
CREATE FUNCTION item_path(item uuid) RETURNS uuid[] LANGUAGE sql STABLE PARALLEL SAFE AS $$
  WITH RECURSIVE up AS (
    SELECT i.id, i.parent_id, 0 AS depth FROM items i WHERE i.id = item
    UNION ALL
    SELECT p.id, p.parent_id, up.depth + 1 FROM items p JOIN up ON p.id = up.parent_id
  )
  SELECT array_agg(id ORDER BY depth) FROM up
$$;
-- +goose StatementEnd
-- Search by owner, by dates and in the trash, within a person's spaces.
CREATE INDEX items_owner ON items (owner_id, space_id);
CREATE INDEX items_created ON items (space_id, created_at);
CREATE INDEX items_modified ON items (space_id, modified_at);
CREATE INDEX items_search_trash ON items USING gin (name_key gin_trgm_ops) WHERE trashed_at IS NOT NULL;
CREATE INDEX links_item_expires ON links (item_id, expires_at);

-- +goose Down
DROP INDEX links_item_expires;
DROP INDEX items_search_trash;
DROP INDEX items_modified;
DROP INDEX items_created;
DROP INDEX items_owner;
DROP FUNCTION item_path(uuid);

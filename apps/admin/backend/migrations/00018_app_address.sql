-- +goose Up
-- The full address people open a product at. The installer knows the chosen host names and supplies it through
-- Admin's settings (APP_ADDRESSES); a product's own manifest never does. Empty: the product's path on this server.
ALTER TABLE apps ADD COLUMN address text NOT NULL DEFAULT '' CHECK (address = '' OR address ~ '^https?://[a-z0-9.-]+(:[0-9]{1,5})?(/[a-z0-9/-]*)?/$');

-- +goose Down
ALTER TABLE apps DROP COLUMN address;

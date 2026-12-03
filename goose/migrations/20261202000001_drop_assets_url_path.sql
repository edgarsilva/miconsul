-- +goose Up
ALTER TABLE assets DROP COLUMN url_path;

-- +goose Down
ALTER TABLE assets ADD COLUMN url_path TEXT NOT NULL DEFAULT '';

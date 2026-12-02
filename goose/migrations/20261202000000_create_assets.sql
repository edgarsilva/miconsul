-- +goose Up
CREATE TABLE assets (
  id INTEGER PRIMARY KEY,
  uid TEXT NOT NULL,
  key TEXT NOT NULL,
  url_path TEXT NOT NULL,
  content_type TEXT NOT NULL,
  size INTEGER NOT NULL DEFAULT 0,
  width INTEGER NOT NULL DEFAULT 0,
  height INTEGER NOT NULL DEFAULT 0,
  owner_type TEXT NOT NULL,
  owner_id INTEGER NOT NULL,
  created_at DATETIME,
  updated_at DATETIME
);

CREATE UNIQUE INDEX idx_assets_uid ON assets (uid);
CREATE UNIQUE INDEX idx_assets_key ON assets (key);
CREATE INDEX idx_assets_owner ON assets (owner_type, owner_id);

-- +goose Down
DROP TABLE assets;

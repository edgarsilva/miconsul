-- +goose Up
CREATE UNIQUE INDEX idx_users_ext_id_unique ON users(ext_id) WHERE ext_id != '';

-- +goose Down
DROP INDEX idx_users_ext_id_unique;

-- +goose Up
ALTER TABLE appointments ADD COLUMN via_sms NUMERIC NOT NULL DEFAULT 0;
ALTER TABLE patients ADD COLUMN via_sms NUMERIC NOT NULL DEFAULT 0;

-- +goose Down

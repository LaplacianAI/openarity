-- +goose NO TRANSACTION
-- +goose Up
-- What 095000 added to messages, proven and made quick, beside its writers:
-- the table is large. The key holds already, as the column is all NULL.
ALTER TABLE messages VALIDATE CONSTRAINT messages_device_fkey;

-- What a device's row going (with its person, or its channel) looks up, to
-- empty device_id. Without it each would read every message.
CREATE INDEX CONCURRENTLY IF NOT EXISTS messages_device_idx
    ON messages (device_id) WHERE device_id IS NOT NULL;

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS messages_device_idx;

-- +goose NO TRANSACTION
-- +goose Up
-- What 095000 added to messages, proven and made quick, beside its writers:
-- the table is large. The key holds already, as the column is all NULL.
ALTER TABLE messages VALIDATE CONSTRAINT messages_device_fkey;

-- What a device's row going (with its person, or its channel) looks up, to
-- empty device_id, and what was said on one that is signed out. Without it
-- each would read every message. A concurrent build that fails leaves an
-- INVALID index behind, which IF NOT EXISTS would take as done, so one left by
-- an earlier try is dropped first (as 20261231094200 does).
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_index i
               WHERE i.indexrelid = to_regclass('messages_device_idx') AND NOT i.indisvalid) THEN
        DROP INDEX messages_device_idx;
    END IF;
END $$;
-- +goose StatementEnd
CREATE INDEX CONCURRENTLY IF NOT EXISTS messages_device_idx
    ON messages (device_id) WHERE device_id IS NOT NULL;

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS messages_device_idx;

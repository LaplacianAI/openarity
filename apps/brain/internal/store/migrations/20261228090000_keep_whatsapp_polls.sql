-- +goose Up
SET LOCAL lock_timeout = '3s';

-- A poll's part is kept 30 days, not one: a vote names the poll's message,
-- and this is how it is read back to the part that asked it, so to the
-- surface it answers. whatsapp_sent holds a day of parts, so the index is
-- built in the migration's transaction.
ALTER TABLE whatsapp_sent ADD COLUMN poll boolean NOT NULL DEFAULT false;
CREATE INDEX whatsapp_sent_poll_message_idx ON whatsapp_sent (channel_id, message_id) WHERE poll;

-- +goose Down
SET LOCAL lock_timeout = '3s';

DROP INDEX whatsapp_sent_poll_message_idx;
ALTER TABLE whatsapp_sent DROP COLUMN poll;

-- +goose NO TRANSACTION
-- +goose Up
-- A WhatsApp connection asks, of each message its own device sent, whether a
-- channel on the number sent it (WhatsAppSentOnNumber): by its message id,
-- which no index led with. Built without holding writes, so a failed build
-- leaves an INVALID index behind: IF NOT EXISTS lets the retry go on after
-- it is dropped by hand (DROP INDEX CONCURRENTLY whatsapp_sent_message_idx),
-- as runs_bot_idx's says.
CREATE INDEX CONCURRENTLY IF NOT EXISTS whatsapp_sent_message_idx ON whatsapp_sent (message_id);

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS whatsapp_sent_message_idx;

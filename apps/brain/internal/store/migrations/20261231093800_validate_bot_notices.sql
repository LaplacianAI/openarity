-- +goose Up
-- Proven on the rows already there under a lock that lets writes through.
SET LOCAL lock_timeout = '3s';
ALTER TABLE notices VALIDATE CONSTRAINT notices_bot_fkey;
ALTER TABLE notices VALIDATE CONSTRAINT notices_bot_in_team;
ALTER TABLE pending_senders VALIDATE CONSTRAINT pending_senders_notice_bot_fkey;

-- +goose Down
-- Validating leaves nothing to undo; the keys go with the migration before.
SELECT 1;

-- +goose Up
-- Proven on the rows already there under a lock that lets writes through.
SET LOCAL lock_timeout = '3s';
ALTER TABLE bots VALIDATE CONSTRAINT bots_agent_present;
ALTER TABLE channels VALIDATE CONSTRAINT channels_custom_agent_present;

-- +goose Down
-- Validating leaves nothing to undo; the checks go with the migration before.
SELECT 1;

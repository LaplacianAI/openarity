-- +goose Up
-- Proven on the rows already there under a lock that lets writes through.
SET LOCAL lock_timeout = '3s';
ALTER TABLE sessions VALIDATE CONSTRAINT sessions_agent_fkey;
ALTER TABLE sessions VALIDATE CONSTRAINT sessions_agent_in_team;
ALTER TABLE channels VALIDATE CONSTRAINT channels_default_agent_fkey;
ALTER TABLE channels VALIDATE CONSTRAINT channels_account_ref_present;

-- +goose Down
-- Validating leaves nothing to undo; the keys go with the migration before.
SELECT 1;

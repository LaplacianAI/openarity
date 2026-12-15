-- +goose Up
-- Proven on the rows already there under a lock that lets writes through.
SET LOCAL lock_timeout = '3s';
ALTER TABLE sessions VALIDATE CONSTRAINT sessions_agent_fkey;

-- +goose Down
-- Validating leaves nothing to undo; the key goes with the migration before.
SELECT 1;

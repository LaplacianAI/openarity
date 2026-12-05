-- +goose Up
-- Proven on the rows already there under a lock that lets writes through.
SET LOCAL lock_timeout = '3s';
ALTER TABLE improvement_proposals VALIDATE CONSTRAINT improvement_proposals_kind_known;
ALTER TABLE improvement_proposals VALIDATE CONSTRAINT improvement_proposals_harness;
ALTER TABLE improvement_proposals VALIDATE CONSTRAINT improvement_proposals_memory;
ALTER TABLE improvement_proposals VALIDATE CONSTRAINT improvement_proposals_session;
ALTER TABLE improvement_proposals VALIDATE CONSTRAINT improvement_proposals_memory_request;

-- +goose Down
-- Validating leaves nothing to undo; the constraints go with the migration before.
SELECT 1;

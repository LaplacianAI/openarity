-- +goose Up
-- Proven on the rows already there under a lock that lets writes through:
-- the handed event kind, and a run's chain key, its team and its hop.
SET LOCAL lock_timeout = '3s';
ALTER TABLE run_events VALIDATE CONSTRAINT run_events_kind_known;
ALTER TABLE runs VALIDATE CONSTRAINT runs_chain_id_fkey;
ALTER TABLE runs VALIDATE CONSTRAINT runs_chain_in_team;
ALTER TABLE runs VALIDATE CONSTRAINT runs_chain_hop_with_chain;
ALTER TABLE runs VALIDATE CONSTRAINT runs_chain_hop_range;

-- +goose Down
-- Validating leaves nothing to undo; the constraints go with the migration before.
SELECT 1;

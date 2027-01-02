-- What the transcripts from before their levels were kept (transcript_levels)
-- were written with: what each one's agent holds today, as nobody knows what it
-- held then. Without this, a server taken off an agent, or opened, before its
-- next run in a conversation would hand what it answered there to those who
-- could not use it.

-- +goose Up
INSERT INTO transcript_levels (transcript, level, session_id)
SELECT DISTINCT r.transcript, held.level, r.session_id
FROM (
    SELECT a.agent_id, a.hub, a.team_id, agent_holds(a.agent_id, a.hub, a.team_id) AS level
    FROM (SELECT DISTINCT agent_id, hub, team_id FROM runs
          WHERE parent_run_id IS NULL AND NOT builder AND transcript IS NOT NULL AND session_id IS NOT NULL) a
) held
JOIN runs r ON r.agent_id IS NOT DISTINCT FROM held.agent_id AND r.hub = held.hub AND r.team_id = held.team_id
WHERE held.level <> 'everyone'
  AND r.parent_run_id IS NULL AND NOT r.builder AND r.transcript IS NOT NULL AND r.session_id IS NOT NULL
ON CONFLICT (transcript, level) DO NOTHING;

-- +goose Down
SELECT 1; -- They go with the table, which an earlier migration made.

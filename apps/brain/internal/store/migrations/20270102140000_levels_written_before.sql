-- What the transcripts from before their levels were kept (transcript_levels)
-- were written with: what each one's agent holds today, as nobody knows what it
-- held then. Without this, a server taken off an agent, or opened, before its
-- next run in a conversation would hand what it answered there to those who
-- could not use it. An agent is asked once, however many runs it has had.

-- +goose Up
SET LOCAL lock_timeout = '3s';

WITH kept AS MATERIALIZED (
    SELECT DISTINCT transcript, session_id, agent_id, hub, team_id FROM runs
    WHERE parent_run_id IS NULL AND NOT builder AND transcript IS NOT NULL AND session_id IS NOT NULL
), held AS MATERIALIZED (
    SELECT a.agent_id, a.hub, a.team_id, agent_holds(a.agent_id, a.hub, a.team_id) AS level
    FROM (SELECT DISTINCT agent_id, hub, team_id FROM kept) a
)
INSERT INTO transcript_levels (transcript, level, session_id)
SELECT DISTINCT k.transcript, h.level, k.session_id
FROM kept k JOIN held h ON h.team_id = k.team_id AND h.hub = k.hub AND h.agent_id IS NOT DISTINCT FROM k.agent_id
WHERE h.level <> 'everyone'
ON CONFLICT (transcript, level) DO NOTHING;

-- +goose Down
SELECT 1; -- They go with the table, which an earlier migration made.

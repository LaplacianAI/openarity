-- +goose Up

-- Each agent keeps its own transcript in a conversation: what it did there,
-- its tool calls and results, never another agent's. A run's transcript is
-- chosen when the run is made, by agent_transcript, so every insert that makes
-- a top-level run names it the same way.

-- The agent a run is by, from the run's own columns and never its name, which
-- any agent may share: the builder, then the agent's id, then, for a hub run
-- with no agent, the built-in orchestrator. A run by an agent since deleted
-- (agent_id is set NULL) is the orchestrator's if it was a hub run, as the
-- orchestrator is the hub once a team's hub agent is gone, and otherwise
-- nobody's: NULL.
-- +goose StatementBegin
CREATE FUNCTION run_agent(agent_id uuid, hub boolean, builder boolean) RETURNS text
LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE
        WHEN builder THEN 'builder'
        WHEN agent_id IS NOT NULL THEN agent_id::text
        WHEN hub THEN 'orchestrator'
    END
$$;
-- +goose StatementEnd

-- Before this, every top-level run in a conversation shared 'session:<id>'.
-- The agent of the newest top-level run on that key keeps it, so the agent
-- answering a conversation today carries on with all it did there. Every
-- other agent gets 'session:<id>:agent:<agent>', as does every agent in a
-- conversation with no run on the old key, a new one included. No new run is
-- given the old key unless its agent is that one, so who keeps it never
-- changes, and no stored transcript is moved. An old key whose agent is
-- nobody's (see run_agent) is kept by nobody.
-- +goose StatementBegin
CREATE FUNCTION agent_transcript(conversation uuid, agent_id uuid, hub boolean, builder boolean) RETURNS text
LANGUAGE sql STABLE AS $$
    SELECT CASE
        WHEN (SELECT run_agent(r.agent_id, r.hub, r.builder) FROM runs r
              WHERE r.transcript = 'session:' || conversation::text AND r.parent_run_id IS NULL
              ORDER BY r.created_at DESC, r.id DESC
              LIMIT 1) = run_agent(agent_id, hub, builder)
        THEN 'session:' || conversation::text
        ELSE 'session:' || conversation::text || ':agent:' || run_agent(agent_id, hub, builder)
    END
$$;
-- +goose StatementEnd

-- +goose Down
DROP FUNCTION agent_transcript(uuid, uuid, boolean, boolean);
DROP FUNCTION run_agent(uuid, boolean, boolean);

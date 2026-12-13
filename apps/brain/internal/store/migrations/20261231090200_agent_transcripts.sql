-- +goose Up

-- Each agent keeps its own transcript in a conversation: what it did there,
-- its tool calls and results, never another agent's. A run's transcript is
-- chosen when the run is made, by this one rule, so every insert that makes a
-- top-level run names it the same way.
--
-- An agent is its id, or for the built-in orchestrator and the builder, which
-- have none, the name a run of theirs is stored under: coalesce(agent_id,
-- agent_name), as a run records it.
--
-- Before this, every top-level run in a conversation shared 'session:<id>'.
-- The agent that wrote the newest top-level run on that key keeps it, so the
-- agent answering a conversation today carries on with all it did there; any
-- other agent gets 'session:<id>:agent:<agent>'. No new run is given the old
-- key unless its agent is that one, so who keeps it never changes, and no
-- stored transcript is moved.
-- +goose StatementBegin
CREATE FUNCTION agent_transcript(conversation uuid, agent text) RETURNS text
LANGUAGE sql STABLE AS $$
    SELECT CASE
        WHEN (SELECT coalesce(r.agent_id::text, r.agent_name) FROM runs r
              WHERE r.transcript = 'session:' || conversation::text AND r.parent_run_id IS NULL
              ORDER BY r.created_at DESC, r.id DESC
              LIMIT 1) = agent
        THEN 'session:' || conversation::text
        ELSE 'session:' || conversation::text || ':agent:' || agent
    END
$$;
-- +goose StatementEnd

-- +goose Down
DROP FUNCTION agent_transcript(uuid, text);

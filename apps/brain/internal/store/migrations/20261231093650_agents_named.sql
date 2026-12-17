-- +goose Up
SET LOCAL lock_timeout = '3s';

-- Every channel names the agent that answers it: a bot its agent, a custom
-- channel its default; the hub answers no channel. Rows from before are
-- given their team's chosen hub agent, the agent that answered them until
-- now. A live team with none chosen ran the built-in orchestrator, which is
-- no agent, and the move stops for it rather than guess one. A deleted team
-- (restorable, answering nothing) with none chosen is given its oldest
-- agent, so its restore finds every bot answered; one with no agent at all
-- stops the move too. Dashboard conversations, but for a schedule's or a
-- watcher's, are given theirs in 093655, outside this lock.
LOCK TABLE bots, channels IN SHARE ROW EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
DECLARE
    stuck record;
BEGIN
    -- Made in here rather than beside the updates below, which read it, so
    -- sqlc, which reads every migration as schema, sees no table in it.
    CREATE TEMP TABLE given ON COMMIT DROP AS
    SELECT t.id AS team_id,
           coalesce(s.hub_agent_id,
                    CASE WHEN t.deleted_at IS NOT NULL THEN
                        (SELECT a.id FROM agents a WHERE a.team_id = t.id ORDER BY a.created_at, a.id LIMIT 1)
                    END) AS agent_id,
           t.deleted_at IS NOT NULL AS deleted
    FROM teams t
    LEFT JOIN team_settings s ON s.team_id = t.id;

    SELECT g.team_id, g.deleted INTO stuck FROM given g
    WHERE g.agent_id IS NULL
      AND (EXISTS (SELECT 1 FROM bots b WHERE b.team_id = g.team_id AND b.agent_id IS NULL)
        OR EXISTS (SELECT 1 FROM channels c WHERE c.team_id = g.team_id AND c.provider = 'custom'
                   AND c.default_agent_id IS NULL))
    LIMIT 1;
    IF stuck.deleted THEN
        RAISE EXCEPTION 'deleted team % has bots or custom channels with no agent, and no agent to give them; restore it (POST /teams/{id}/restore), choose an agent for them, and delete it again', stuck.team_id;
    ELSIF stuck.team_id IS NOT NULL THEN
        RAISE EXCEPTION 'team % has bots or custom channels with no agent and no hub agent to give them; choose an agent for them first (bots.agent_id, channels.default_agent_id, or team_settings.hub_agent_id)', stuck.team_id;
    END IF;
    -- A channel already holding a bot of the agent its agentless bot is
    -- given would hold two bots of one agent.
    IF EXISTS (SELECT 1 FROM bots b JOIN given g ON g.team_id = b.team_id
               WHERE b.agent_id IS NULL
                 AND EXISTS (SELECT 1 FROM bots o WHERE o.channel_id = b.channel_id
                             AND o.agent_id = g.agent_id)) THEN
        RAISE EXCEPTION 'a channel has an agentless bot beside a bot of its team''s hub agent; remove one first';
    END IF;
END;
$$;
-- +goose StatementEnd

UPDATE bots b SET agent_id = g.agent_id, updated_at = now()
FROM given g
WHERE g.team_id = b.team_id AND b.agent_id IS NULL;

UPDATE channels c SET default_agent_id = g.agent_id
FROM given g
WHERE g.team_id = c.team_id AND c.provider = 'custom' AND c.default_agent_id IS NULL;

-- Proven in the next migration. A check rather than NOT NULL keeps the
-- column's type, and so every reader of it, as it is.
ALTER TABLE bots
    ADD CONSTRAINT bots_agent_present CHECK (agent_id IS NOT NULL) NOT VALID;
ALTER TABLE channels
    ADD CONSTRAINT channels_custom_agent_present
        CHECK (provider <> 'custom' OR default_agent_id IS NOT NULL) NOT VALID;
DROP INDEX bots_channel_hub_key;

-- +goose Down
SET LOCAL lock_timeout = '3s';
-- The agents given stay: they lose nothing, and the hub's bot key holds
-- with none left agentless.
ALTER TABLE channels DROP CONSTRAINT channels_custom_agent_present;
ALTER TABLE bots DROP CONSTRAINT bots_agent_present;
CREATE UNIQUE INDEX bots_channel_hub_key ON bots (channel_id) WHERE agent_id IS NULL;

-- +goose Up
SET LOCAL lock_timeout = '3s';

-- Every channel names the agent that answers it: a bot its agent, a custom
-- channel its default; the hub answers no channel. A dashboard conversation
-- is started with its agent (sessions.agent_id), which the API requires.
-- Rows from before are given their team's chosen hub agent, the agent that
-- answered them until now; a team with none chosen ran the built-in
-- orchestrator, which is no agent, and the move stops for it rather than
-- guess one.
LOCK TABLE bots, channels IN SHARE ROW EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
DECLARE
    stuck uuid;
BEGIN
    SELECT t.id INTO stuck FROM teams t
    LEFT JOIN team_settings s ON s.team_id = t.id
    WHERE s.hub_agent_id IS NULL
      AND (EXISTS (SELECT 1 FROM bots b WHERE b.team_id = t.id AND b.agent_id IS NULL)
        OR EXISTS (SELECT 1 FROM channels c WHERE c.team_id = t.id AND c.provider = 'custom'
                   AND c.default_agent_id IS NULL))
    LIMIT 1;
    IF stuck IS NOT NULL THEN
        RAISE EXCEPTION 'team % has bots or custom channels with no agent and no hub agent to give them; choose an agent for them first (bots.agent_id, channels.default_agent_id, or team_settings.hub_agent_id)', stuck;
    END IF;
    -- A channel already holding a bot of its team's hub agent would hold
    -- two of one agent once its agentless bot is given it.
    IF EXISTS (SELECT 1 FROM bots b JOIN team_settings s ON s.team_id = b.team_id
               WHERE b.agent_id IS NULL
                 AND EXISTS (SELECT 1 FROM bots o WHERE o.channel_id = b.channel_id
                             AND o.agent_id = s.hub_agent_id)) THEN
        RAISE EXCEPTION 'a channel has an agentless bot beside a bot of its team''s hub agent; remove one first';
    END IF;
END;
$$;
-- +goose StatementEnd

UPDATE bots b SET agent_id = s.hub_agent_id, updated_at = now()
FROM team_settings s
WHERE s.team_id = b.team_id AND b.agent_id IS NULL;

UPDATE channels c SET default_agent_id = s.hub_agent_id
FROM team_settings s
WHERE s.team_id = c.team_id AND c.provider = 'custom' AND c.default_agent_id IS NULL;

-- A dashboard conversation answered by the hub so far keeps its agent, fixed
-- for it, as one started with a pick is. A builder's is the builder's.
UPDATE sessions x SET agent_id = s.hub_agent_id
FROM channels c, team_settings s
WHERE c.id = x.channel_id AND c.provider = 'dashboard' AND s.team_id = x.team_id
  AND x.agent_id IS NULL AND NOT x.builder AND s.hub_agent_id IS NOT NULL;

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

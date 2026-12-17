-- +goose Up
-- A dashboard conversation answered by the hub so far keeps its agent, fixed
-- for it, as one started with a pick is; a builder's is the builder's. Apart
-- from 093650 so its lock on bots and channels is not held while every
-- conversation is read: this takes no table lock, and holds only the rows
-- it changes. A team with no hub agent leaves its conversations with none,
-- each answered by nobody and told so. A schedule's or a watcher's session
-- on the dashboard is its trigger's, which names its own agent, and is left
-- as it is.
UPDATE sessions x SET agent_id = s.hub_agent_id
FROM channels c, team_settings s
WHERE c.id = x.channel_id AND c.provider = 'dashboard' AND s.team_id = x.team_id
  AND x.agent_id IS NULL AND NOT x.builder AND s.hub_agent_id IS NOT NULL
  AND x.schedule_id IS NULL AND x.watcher_id IS NULL;

-- +goose Down
-- The agents given stay: a conversation started with one keeps it, and the
-- code before 093650 reads a NULL as the hub, which these were.
SELECT 1;

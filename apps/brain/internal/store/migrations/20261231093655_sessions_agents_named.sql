-- +goose NO TRANSACTION
-- +goose Up
-- A dashboard conversation answered by the hub so far keeps its agent, fixed
-- for it, as one started with a pick is; a builder's is the builder's. Apart
-- from 093650 so its lock on bots and channels is not held while every
-- conversation is read: this takes no table lock, and holds only the rows
-- of one batch at a time, committing each, so a large sessions table is not
-- one long transaction. Stopped part way, it is run again and goes on: it
-- changes only conversations still naming no agent. A team with no hub
-- agent leaves its conversations with none, each answered by nobody and told
-- so. A schedule's or a watcher's session on the dashboard is its
-- trigger's, which names its own agent, and is left as it is.
-- +goose StatementBegin
DO $$
DECLARE
    done int;
BEGIN
    LOOP
        UPDATE sessions x SET agent_id = s.hub_agent_id
        FROM channels c, team_settings s
        WHERE x.id IN (
                SELECT y.id FROM sessions y
                JOIN channels yc ON yc.id = y.channel_id AND yc.provider = 'dashboard'
                JOIN team_settings ys ON ys.team_id = y.team_id AND ys.hub_agent_id IS NOT NULL
                WHERE y.agent_id IS NULL AND NOT y.builder
                  AND y.schedule_id IS NULL AND y.watcher_id IS NULL
                LIMIT 5000)
          AND c.id = x.channel_id AND s.team_id = x.team_id;
        GET DIAGNOSTICS done = ROW_COUNT;
        EXIT WHEN done = 0;
        COMMIT;
    END LOOP;
END;
$$;
-- +goose StatementEnd

-- +goose Down
-- The agents given stay: a conversation started with one keeps it, and the
-- code before 093650 reads a NULL as the hub, which these were.
SELECT 1;

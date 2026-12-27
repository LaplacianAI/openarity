-- +goose Up
-- Every schedule and watcher names the agent it runs, as every channel has
-- since 093650. One the hub ran is given its team's hub agent, which ran it
-- until now, so it keeps its conversation: a transcript is by the agent, the
-- hub's or not (run_agent). A team that chose no hub agent ran the built-in
-- orchestrator, which is no agent: its active ones pause as no_agent, for a
-- person to choose one. no_agent is also what an agent deleted leaves, which
-- was target_gone.
--
-- Not one to roll: a brain from before it writes target_gone and hub = true,
-- which the checks below refuse. Its processes are stopped first
-- (deployment/README.md, "Upgrading across 20261231096300").
--
-- An agent deleted at the same moment holds its row and waits for these tables
-- to clear agent_id, while the updates below wait for the agent: Postgres ends
-- one of the two. When it is this, nothing was changed, and it is run again.
SET LOCAL lock_timeout = '3s';
LOCK TABLE schedules, watchers IN ACCESS EXCLUSIVE MODE;

ALTER TABLE schedules DROP CONSTRAINT schedules_paused_reason_known;
ALTER TABLE watchers DROP CONSTRAINT watchers_paused_reason_known;

UPDATE schedules SET paused_reason = 'no_agent' WHERE paused_reason = 'target_gone';
UPDATE watchers SET paused_reason = 'no_agent' WHERE paused_reason = 'target_gone';

-- An agent's change still waiting for its maker's yes may give one back to
-- the hub: the same agent. With none to give, the rest of what it changes
-- waits on, and one that changed nothing else is dropped.
UPDATE schedules s
SET pending = jsonb_set(s.pending #- '{schedule,Hub}', '{schedule,AgentID}', to_jsonb(ts.hub_agent_id))
FROM team_settings ts
WHERE ts.team_id = s.team_id AND ts.hub_agent_id IS NOT NULL
  AND s.pending #>> '{schedule,Hub}' = 'true';
UPDATE watchers w
SET pending = jsonb_set(w.pending #- '{watcher,Hub}', '{watcher,AgentID}', to_jsonb(ts.hub_agent_id))
FROM team_settings ts
WHERE ts.team_id = w.team_id AND ts.hub_agent_id IS NOT NULL
  AND w.pending #>> '{watcher,Hub}' = 'true';
UPDATE schedules
SET pending = NULL, pending_run = NULL, pending_in = NULL, pending_at = NULL, yes_code = NULL
WHERE pending #>> '{schedule,Hub}' = 'true'
  AND jsonb_strip_nulls(pending #- '{schedule,Hub}') -> 'schedule' = '{}';
UPDATE watchers
SET pending = NULL, pending_run = NULL, pending_in = NULL, pending_at = NULL, yes_code = NULL
WHERE pending #>> '{watcher,Hub}' = 'true'
  AND jsonb_strip_nulls(pending #- '{watcher,Hub}') -> 'watcher' = '{}';
UPDATE schedules SET pending = pending #- '{schedule,Hub}' WHERE pending #>> '{schedule,Hub}' = 'true';
UPDATE watchers SET pending = pending #- '{watcher,Hub}' WHERE pending #>> '{watcher,Hub}' = 'true';

UPDATE schedules s SET agent_id = ts.hub_agent_id, hub = false
FROM team_settings ts
WHERE s.hub AND ts.team_id = s.team_id AND ts.hub_agent_id IS NOT NULL;
UPDATE watchers w SET agent_id = ts.hub_agent_id, hub = false
FROM team_settings ts
WHERE w.hub AND ts.team_id = w.team_id AND ts.hub_agent_id IS NOT NULL;

UPDATE schedules SET
    hub = false,
    paused_reason = CASE WHEN status = 'active' THEN 'no_agent' ELSE paused_reason END,
    next_fire_at  = CASE WHEN status = 'active' THEN NULL ELSE next_fire_at END,
    retry_at      = NULL,
    status        = CASE WHEN status = 'active' THEN 'paused' ELSE status END
WHERE hub;
UPDATE watchers SET
    hub = false,
    paused_reason = CASE WHEN status = 'active' THEN 'no_agent' ELSE paused_reason END,
    next_check_at = CASE WHEN status = 'active' THEN NULL ELSE next_check_at END,
    status        = CASE WHEN status = 'active' THEN 'paused' ELSE status END
WHERE hub;

-- Proven in the next migration. The columns go in a later release, once
-- nothing running reads them.
ALTER TABLE schedules
    ADD CONSTRAINT schedules_paused_reason_known CHECK (paused_reason IN
        ('by_person', 'failing', 'maker_cannot_run', 'maker_gone', 'no_agent')) NOT VALID,
    ADD CONSTRAINT schedules_not_the_hubs CHECK (NOT hub) NOT VALID;
ALTER TABLE watchers
    ADD CONSTRAINT watchers_paused_reason_known CHECK (paused_reason IN
        ('by_person', 'failing', 'maker_cannot_run', 'maker_gone', 'no_agent')) NOT VALID,
    ADD CONSTRAINT watchers_not_the_hubs CHECK (NOT hub) NOT VALID;

-- +goose Down
SET LOCAL lock_timeout = '3s';
-- The agents given stay, and one paused for want of an agent stays paused:
-- the code before reads both as it does an agent chosen, and one deleted.
ALTER TABLE watchers
    DROP CONSTRAINT watchers_not_the_hubs,
    DROP CONSTRAINT watchers_paused_reason_known;
ALTER TABLE schedules
    DROP CONSTRAINT schedules_not_the_hubs,
    DROP CONSTRAINT schedules_paused_reason_known;
UPDATE schedules SET paused_reason = 'target_gone' WHERE paused_reason = 'no_agent';
UPDATE watchers SET paused_reason = 'target_gone' WHERE paused_reason = 'no_agent';
ALTER TABLE schedules ADD CONSTRAINT schedules_paused_reason_known CHECK (paused_reason IN
    ('by_person', 'failing', 'maker_cannot_run', 'maker_gone', 'target_gone'));
ALTER TABLE watchers ADD CONSTRAINT watchers_paused_reason_known CHECK (paused_reason IN
    ('by_person', 'failing', 'maker_cannot_run', 'maker_gone', 'target_gone'));

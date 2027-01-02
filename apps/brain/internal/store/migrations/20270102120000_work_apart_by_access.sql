-- Everyone who wrote to an agent in a conversation shared its transcript, and
-- with it what its tools answered: a guest's message steered work that held an
-- admin's tools, and a guest's run was sent the admin's results. An agent now
-- keeps a transcript for each level of access in a conversation, where people
-- there may not all use the same of what it holds.

-- +goose Up
SET LOCAL lock_timeout = '3s';

-- The levels of what an agent holds (access): of the MCP servers and tools it
-- is granted and of the sandbox, and of what the agents it can give work to
-- hold, as their reports reach it. The orchestrator of a team with no hub
-- agent can give work to all of them; the builder, no agent and no hub, to
-- none. A server counts where each tool granted of it is open wider too: the
-- files in its room are the whole server's (keep_file).
-- +goose StatementBegin
CREATE FUNCTION agent_holds(agent uuid, hub boolean, team uuid) RETURNS SETOF text
LANGUAGE sql STABLE AS $$
    WITH RECURSIVE reached AS (
        SELECT a.id, a.delegation, a.workspace FROM agents a
        WHERE a.team_id = team AND (a.id = agent OR (agent IS NULL AND hub))
      UNION
        SELECT d.id, d.delegation, d.workspace FROM reached r
        JOIN agents d ON d.team_id = team
         AND (r.delegation = 'team' OR (r.delegation = 'listed' AND EXISTS (
                SELECT 1 FROM agent_delegates g WHERE g.agent_id = r.id AND g.delegate_id = d.id)))
    )
        SELECT s.used_by FROM reached r
        JOIN agent_mcp_servers g ON g.agent_id = r.id JOIN mcp_servers s ON s.id = g.mcp_server_id
      UNION
        SELECT t.used_by FROM reached r
        JOIN agent_mcp_servers g ON g.agent_id = r.id
        JOIN mcp_tool_access t ON t.mcp_server_id = g.mcp_server_id AND (g.allow IS NULL OR t.tool = ANY (g.allow))
      UNION
        SELECT ts.sandbox_used_by FROM reached r
        JOIN team_settings ts ON ts.team_id = team AND ts.sandbox_provider <> 'none'
        WHERE r.workspace
$$;
-- +goose StatementEnd

-- The levels that a transcript was written with: what its agent, and those it
-- gave work to, held as each of its runs was built (NoteHeldLevels). What an
-- agent holds can shrink or open up, and what it was told before is there still.
-- 'everyone' is none to keep, as anyone may use that.
CREATE TABLE transcript_levels (
    transcript text NOT NULL,
    level      text NOT NULL CHECK (level IN ('members', 'admins')),
    session_id uuid NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    PRIMARY KEY (transcript, level)
);
CREATE INDEX transcript_levels_session ON transcript_levels (session_id);

-- What of an agent's someone may use, in a team: '' for all of what it holds
-- and of what its full transcript, written, was written with, which keeps the
-- key it has; else the level they have, 'members' or 'everyone'.
-- +goose StatementBegin
CREATE FUNCTION agent_access(agent uuid, hub boolean, team uuid, person uuid, written text) RETURNS text
LANGUAGE sql STABLE AS $$
    SELECT CASE
        WHEN NOT EXISTS (
            SELECT 1 FROM (SELECT agent_holds(agent, hub, team) AS level
                           UNION SELECT l.level FROM transcript_levels l WHERE l.transcript = written) held
            WHERE NOT may_use(held.level, team, person)) THEN ''
        WHEN may_use('members', team, person) THEN 'members'
        ELSE 'everyone'
    END
$$;
-- +goose StatementEnd

-- The transcript an agent keeps in a conversation for someone: the one it has
-- had, for whoever may use all of what it holds, and one of their level's
-- beside it for anyone else. Access that changed since moves them to another.
-- The function of four arguments stays for the brains running as this comes.
-- +goose StatementBegin
CREATE FUNCTION agent_transcript(conversation uuid, agent_id uuid, hub boolean, builder boolean, person uuid) RETURNS text
LANGUAGE sql STABLE AS $$
    SELECT CASE a.level
        WHEN '' THEN a.written
        ELSE 'session:' || conversation::text || ':agent:' || run_agent(agent_id, hub, builder) || ':for:' || a.level
    END
    FROM (SELECT f.written, agent_access(agent_id, hub, (SELECT s.team_id FROM sessions s WHERE s.id = conversation),
                                         person, f.written) AS level
          FROM (SELECT agent_transcript(conversation, agent_id, hub, builder) AS written) f) a
$$;
-- +goose StatementEnd

-- Who wrote a steer: the run that answers what came too late is for them.
ALTER TABLE agent_steers ADD COLUMN user_id uuid REFERENCES users (id) ON DELETE SET NULL;

-- Whether two runs are one agent's work for one level of access: their trees
-- keep one transcript.
-- +goose StatementBegin
CREATE FUNCTION same_work(a uuid, b uuid) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT EXISTS (
        SELECT 1 FROM runs x JOIN runs xr ON xr.id = x.root_run_id, runs y JOIN runs yr ON yr.id = y.root_run_id
        WHERE x.id = a AND y.id = b AND run_steer_key(xr.transcript, xr.id) = run_steer_key(yr.transcript, yr.id))
$$;
-- +goose StatementEnd

-- A file a tool returned is its run's, and the chat's once it was sent there.
-- Those sent before this are marked by the migration after it.
ALTER TABLE attachments ADD COLUMN sent_at timestamptz;

-- +goose Down
SET LOCAL lock_timeout = '3s';

ALTER TABLE attachments DROP COLUMN sent_at;
ALTER TABLE agent_steers DROP COLUMN user_id;
DROP FUNCTION same_work(uuid, uuid);
DROP FUNCTION agent_transcript(uuid, uuid, boolean, boolean, uuid);
DROP FUNCTION agent_access(uuid, boolean, uuid, uuid, text);
DROP TABLE transcript_levels;
DROP FUNCTION agent_holds(uuid, boolean, uuid);

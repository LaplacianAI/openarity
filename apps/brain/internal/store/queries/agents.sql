-- name: CreateAgent :one
INSERT INTO agents (
    team_id, name, description, kind, instructions,
    model_name, max_tokens, temperature, pattern, max_steps, steer_continuations,
    output_schema, parser, parser_model_name, parser_max_tokens, parser_temperature,
    token_budget, delegation, web, browser, workspace, schedule, code
) VALUES (
    $1, $2, $3, $4, $5,
    $6, $7, $8, $9, $10, $11,
    $12, $13, $14, $15, $16,
    $17, $18, $19, $20, $21, $22, $23
) RETURNING *;

-- name: GetAgent :one
SELECT * FROM agents WHERE id = $1;

-- Whether the team has this agent: what a channel or a conversation names to
-- answer it must be one of its own team's.
-- name: TeamHasAgent :one
SELECT EXISTS (SELECT 1 FROM agents WHERE id = sqlc.arg('id') AND team_id = sqlc.arg('team_id'))::bool AS has;

-- name: ListAgentsByTeam :many
SELECT sqlc.embed(a),
    (SELECT count(*) FROM agent_mcp_servers g WHERE g.agent_id = a.id) AS server_count,
    (SELECT count(*) FROM agent_skills k WHERE k.agent_id = a.id)      AS skill_count,
    (SELECT count(*) FROM agent_delegates d WHERE d.agent_id = a.id)   AS delegate_count
FROM agents a
WHERE a.team_id = sqlc.arg('team_id')
  AND strpos(lower(a.name), lower(sqlc.arg('q')::text)) > 0
  AND (NOT sqlc.arg('use_cursor')::bool
   OR (a.created_at, a.id) < (sqlc.arg('after_created_at')::timestamptz, sqlc.arg('after_id')::uuid))
ORDER BY a.created_at DESC, a.id DESC
LIMIT sqlc.arg('page_size');

-- kind and team_id are absent on purpose: a replace can change neither.
-- name: UpdateAgent :one
UPDATE agents SET
    name                = sqlc.arg('name'),
    description         = sqlc.arg('description'),
    instructions        = sqlc.arg('instructions'),
    model_name          = sqlc.arg('model_name'),
    max_tokens          = sqlc.arg('max_tokens'),
    temperature         = sqlc.narg('temperature'),
    pattern             = sqlc.arg('pattern'),
    max_steps           = sqlc.arg('max_steps'),
    steer_continuations = sqlc.arg('steer_continuations'),
    output_schema       = sqlc.narg('output_schema'),
    parser              = sqlc.arg('parser'),
    parser_model_name   = sqlc.narg('parser_model_name'),
    parser_max_tokens   = sqlc.narg('parser_max_tokens'),
    parser_temperature  = sqlc.narg('parser_temperature'),
    token_budget        = sqlc.narg('token_budget'),
    delegation          = sqlc.arg('delegation'),
    web                 = sqlc.arg('web'),
    browser             = sqlc.arg('browser'),
    workspace           = sqlc.arg('workspace'),
    schedule            = sqlc.arg('schedule'),
    code                = sqlc.arg('code'),
    updated_at          = now()
WHERE id = sqlc.arg('id')
RETURNING *;

-- name: DeleteAgent :exec
DELETE FROM agents WHERE id = $1;

-- name: AddAgentMCPServer :exec
INSERT INTO agent_mcp_servers (agent_id, mcp_server_id, team_id, allow)
VALUES ($1, $2, $3, $4);

-- name: ClearAgentMCPServers :exec
DELETE FROM agent_mcp_servers WHERE agent_id = $1;

-- name: ListAgentMCPServers :many
SELECT * FROM agent_mcp_servers WHERE agent_id = $1 ORDER BY mcp_server_id;

-- One statement for every skill: each grant is only ids, so there is nothing
-- per row that needs its own INSERT, and one statement is one outbox row.
-- name: AddAgentSkills :exec
INSERT INTO agent_skills (agent_id, skill_id, team_id)
SELECT sqlc.arg('agent_id'), unnest(sqlc.arg('skill_ids')::uuid[]), sqlc.arg('team_id');

-- name: ClearAgentSkills :exec
DELETE FROM agent_skills WHERE agent_id = $1;

-- name: ListAgentSkills :many
SELECT skill_id FROM agent_skills WHERE agent_id = $1 ORDER BY skill_id;

-- One statement for the whole list, as the skills are: one outbox row.
-- name: AddAgentDelegates :exec
INSERT INTO agent_delegates (agent_id, delegate_id, team_id)
SELECT sqlc.arg('agent_id'), unnest(sqlc.arg('delegate_ids')::uuid[]), sqlc.arg('team_id');

-- name: ClearAgentDelegates :exec
DELETE FROM agent_delegates WHERE agent_id = $1;

-- name: ListAgentDelegates :many
SELECT delegate_id FROM agent_delegates WHERE agent_id = $1 ORDER BY delegate_id;

-- A run names its agent; names are unique per team in any case, and
-- agents_team_name_key is on (team_id, lower(name)), so this reads one entry.
-- name: GetAgentByName :one
SELECT * FROM agents
WHERE team_id = sqlc.arg('team_id') AND lower(name) = lower(sqlc.arg('name')::text);

-- What a run binds, read when it starts: each granted server with the grant's
-- allow-list, which is null for every tool on the server.
-- name: ListGrantedMCPServers :many
SELECT sqlc.embed(s), g.allow, c.status AS oauth_status
FROM agent_mcp_servers g
JOIN mcp_servers s ON s.id = g.mcp_server_id
LEFT JOIN mcp_oauth_connections c ON c.server_id = s.id
WHERE g.agent_id = $1
ORDER BY s.name;

-- What a run's MCP tools are, as discovery last found them, so a run binds
-- them without connecting a server it may never call. The allow-list holds
-- the name the server gave, as ListGrantedToolIDs reads it.
-- A tool only an app may call (its visibility leaves out 'model') is never
-- offered to a run, as the MCP Apps extension asks of a host. used_by is who
-- can use it, its own or its server's.
-- name: ListGrantedMCPTools :many
SELECT t.id, t.mcp_server_id, t.name, t.description, t.input_schema, t.annotations, t.ui_resource,
       coalesce(a.used_by, s.used_by)::text AS used_by
FROM agent_mcp_servers g
JOIN mcp_servers s ON s.id = g.mcp_server_id
JOIN mcp_tools t ON t.mcp_server_id = g.mcp_server_id
LEFT JOIN mcp_tool_access a ON a.mcp_server_id = t.mcp_server_id AND a.tool = t.name
WHERE g.agent_id = $1 AND (g.allow IS NULL OR t.name = ANY (g.allow))
  AND (t.ui_visibility IS NULL OR 'model' = ANY (t.ui_visibility))
ORDER BY t.mcp_server_id, t.name;

-- With the body, unlike ListSkillsByTeam: a run hands it to the model when
-- the skill is loaded. One table in the FROM, so sqlc returns db.Skill.
-- name: ListGrantedSkills :many
SELECT * FROM skills
WHERE id IN (SELECT skill_id FROM agent_skills WHERE agent_id = $1)
ORDER BY name;

-- What the graph tool may return as an agent: whom the caller may delegate
-- to. The rest of the team, only those it lists, or nobody; never itself.
-- name: ListReachableAgentIDs :many
SELECT a.id FROM agents a
JOIN agents caller ON caller.id = sqlc.arg('agent_id')::uuid AND caller.team_id = a.team_id
WHERE a.team_id = sqlc.arg('team_id')::uuid AND a.id <> caller.id
  AND (caller.delegation = 'team'
    OR (caller.delegation = 'listed' AND EXISTS (
          SELECT 1 FROM agent_delegates d
          WHERE d.agent_id = caller.id AND d.delegate_id = a.id)))
ORDER BY a.id;

-- What the graph tool may return as a tool: every tool on a server granted
-- to the agent, cut by the grant's allow-list where it has one.
-- name: ListGrantedToolIDs :many
SELECT t.id
FROM agent_mcp_servers g
JOIN mcp_tools t ON t.mcp_server_id = g.mcp_server_id
WHERE g.agent_id = $1 AND (g.allow IS NULL OR t.name = ANY (g.allow))
  AND (t.ui_visibility IS NULL OR 'model' = ANY (t.ui_visibility))
ORDER BY t.id;

-- The hub's reach: every agent, tool and skill in the team, leaving out the
-- hub agent itself when there is one. Empty lists, never nulls.
-- name: ListTeamReach :one
SELECT
    coalesce((SELECT array_agg(a.id ORDER BY a.id) FROM agents a
              WHERE a.team_id = sqlc.arg('team_id')::uuid
                AND a.id IS DISTINCT FROM sqlc.narg('exclude')::uuid), '{}')::uuid[] AS agent_ids,
    coalesce((SELECT array_agg(t.id ORDER BY t.id) FROM mcp_tools t
              WHERE t.team_id = sqlc.arg('team_id')::uuid
                AND (t.ui_visibility IS NULL OR 'model' = ANY (t.ui_visibility))), '{}')::uuid[] AS tool_ids,
    coalesce((SELECT array_agg(k.id ORDER BY k.id) FROM skills k
              WHERE k.team_id = sqlc.arg('team_id')::uuid), '{}')::uuid[] AS skill_ids;

-- Whether the hub has anyone to hand work to.
-- name: CountOtherAgents :one
SELECT count(*) FROM agents
WHERE team_id = sqlc.arg('team_id')::uuid AND id IS DISTINCT FROM sqlc.narg('exclude')::uuid;

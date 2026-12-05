-- name: CreateImprovementProposal :one
INSERT INTO improvement_proposals (
    team_id, agent_id, skill_id, kind, why, hypothesis, scope, signature,
    run_ids, outsider, marks, before, after, pass_id, goal, saves,
    session_id, memory_request_id
) VALUES (
    sqlc.arg(team_id), sqlc.narg(agent_id), sqlc.narg(skill_id), sqlc.arg(kind),
    sqlc.arg(why), sqlc.arg(hypothesis), sqlc.narg(scope), sqlc.narg(signature),
    sqlc.arg(run_ids), sqlc.arg(outsider), sqlc.arg(marks), sqlc.arg(before), sqlc.arg(after),
    sqlc.narg(pass_id), sqlc.arg(goal), sqlc.arg(saves)::text[],
    sqlc.narg(session_id), sqlc.narg(memory_request_id)
) RETURNING *;

-- name: GetImprovementProposal :one
SELECT * FROM improvement_proposals WHERE id = $1 AND team_id = $2;

-- Held for the rest of the transaction, so two decisions on one proposal
-- are made one after the other.
-- name: LockImprovementProposal :one
SELECT * FROM improvement_proposals WHERE id = $1 AND team_id = $2 FOR UPDATE;

-- One page, newest first, in the statuses asked for. A conversation's
-- memory proposals only for who may read every conversation.
-- name: ListImprovementProposals :many
SELECT p.* FROM improvement_proposals p
WHERE p.team_id = sqlc.arg('team_id')
  AND p.status = ANY (sqlc.arg('statuses')::text[])
  AND (p.session_id IS NULL OR sqlc.arg('read_all')::bool)
  AND (sqlc.narg('agent_id')::uuid IS NULL OR p.agent_id = sqlc.narg('agent_id')::uuid)
  AND strpos(lower(p.why || ' ' || p.hypothesis), lower(sqlc.arg('q')::text)) > 0
  -- Flagged: applied changes whose watch found them worse or costlier.
  AND (NOT sqlc.arg('flagged')::bool OR EXISTS (
       SELECT 1 FROM improvement_watches w WHERE w.proposal_id = p.id AND w.status = 'flagged'))
  AND (NOT sqlc.arg('use_cursor')::bool
   OR (p.created_at, p.id) < (sqlc.arg('after_created_at')::timestamptz, sqlc.arg('after_id')::uuid))
ORDER BY p.created_at DESC, p.id DESC
LIMIT sqlc.arg('page_size');

-- name: DecideImprovementProposal :one
UPDATE improvement_proposals
SET status = sqlc.arg('status'), decided_by = sqlc.arg('by'), decided_at = now()
WHERE id = sqlc.arg('id') AND status = 'waiting'
RETURNING *;

-- name: RevertImprovementProposal :one
UPDATE improvement_proposals
SET status = 'reverted', reverted_by = sqlc.arg('by'), reverted_at = now()
WHERE id = sqlc.arg('id') AND status = 'applied'
RETURNING *;

-- The other proposals waiting on the same target, which the one just applied
-- has made stale. A memory proposal changes no agent, so an agent's change
-- leaves its memory proposals waiting.
-- name: WithdrawImprovementProposals :exec
UPDATE improvement_proposals
SET status = 'withdrawn', withdrawn_by = sqlc.arg('applied_id')
WHERE team_id = sqlc.arg('team_id') AND status = 'waiting' AND id <> sqlc.arg('applied_id')
  AND CASE WHEN sqlc.narg('skill_id')::uuid IS NULL
           THEN kind NOT IN ('skill_edit', 'memory_new', 'memory_edit', 'memory_drop')
                AND agent_id = sqlc.arg('agent_id')::uuid
           ELSE skill_id = sqlc.narg('skill_id')::uuid END;

-- The other memory proposals the one just applied has made stale: an edit or
-- drop of the memory it edited or dropped, and a new memory of the same fact
-- for the same owner: the same text, in every prompt or not, until the same
-- day.
-- name: WithdrawMemoryProposals :exec
UPDATE improvement_proposals
SET status = 'withdrawn', withdrawn_by = sqlc.arg('applied_id')
WHERE team_id = sqlc.arg('team_id') AND status = 'waiting' AND id <> sqlc.arg('applied_id')
  AND ((kind IN ('memory_edit', 'memory_drop')
        AND before -> 'memory' ->> 'id' = sqlc.narg('memory_id')::uuid::text)
    OR (kind = 'memory_new'
        AND after -> 'memory' ->> 'text' = sqlc.arg('text')::text
        AND after -> 'memory' ->> 'scope' = sqlc.arg('scope')::text
        AND (after -> 'memory' ->> 'agent_id') IS NOT DISTINCT FROM sqlc.narg('agent_id')::uuid::text
        AND (after -> 'memory' ->> 'session_id') IS NOT DISTINCT FROM sqlc.narg('session_id')::uuid::text
        AND coalesce((after -> 'memory' ->> 'always')::bool, false) = sqlc.arg('always')::bool
        AND (after -> 'memory' ->> 'valid_until') IS NOT DISTINCT FROM sqlc.narg('valid_until')::text));

-- Where a page's memory proposals came from: each request's run, its
-- conversation, and its person while still a member.
-- name: ListMemoryProvenance :many
SELECT r.id, r.run_id, r.session_id, s.kind AS session_kind, s.user_id AS session_user_id, c.name AS channel_name,
       m.user_id AS speaker_id, coalesce(u.name, u.email, '')::text AS speaker_name
FROM memory_requests r
LEFT JOIN sessions s ON s.id = r.session_id
LEFT JOIN channels c ON c.id = s.channel_id
LEFT JOIN team_members m ON m.team_id = r.team_id AND m.user_id = r.user_id
LEFT JOIN users u ON u.id = m.user_id
WHERE r.team_id = sqlc.arg('team_id') AND r.id = ANY (sqlc.arg('ids')::uuid[]);

-- The group conversations a page's memory proposals belong to.
-- name: ListProposalSessions :many
SELECT s.id, s.kind, s.user_id, c.name AS channel_name
FROM sessions s LEFT JOIN channels c ON c.id = s.channel_id
WHERE s.team_id = sqlc.arg('team_id') AND s.id = ANY (sqlc.arg('ids')::uuid[]);

-- A target held for the rest of the transaction, so a person's edit and an
-- approval cannot interleave between the comparison and the write.
-- name: LockAgent :one
SELECT * FROM agents WHERE id = $1 AND team_id = $2 FOR UPDATE;

-- name: LockSkill :one
SELECT * FROM skills WHERE id = $1 AND team_id = $2 FOR UPDATE;

-- name: ListAgentToolNotes :many
SELECT * FROM agent_tool_notes WHERE agent_id = $1 ORDER BY mcp_server_id, tool;

-- name: ClearAgentToolNotes :exec
DELETE FROM agent_tool_notes WHERE agent_id = $1;

-- name: AddAgentToolNote :exec
INSERT INTO agent_tool_notes (agent_id, team_id, mcp_server_id, tool, note)
VALUES ($1, $2, $3, $4, $5);

-- Every agent a skill is granted to, by name: who a change to it reaches.
-- name: ListAgentsHoldingSkill :many
SELECT a.id, a.name FROM agents a
JOIN agent_skills g ON g.agent_id = a.id
WHERE g.skill_id = $1
ORDER BY a.name;

-- An applied skill_new records the agent as it was left and the skill it
-- made, which is what its revert compares and deletes.
-- name: SetImprovementProposalAfter :exec
UPDATE improvement_proposals SET after = sqlc.arg('after') WHERE id = sqlc.arg('id');

-- Names for the ids a proposal's changes carry, within the team. A deleted
-- one has no row, and is shown by its id.
-- name: ListTeamAgentNames :many
SELECT id, name FROM agents WHERE team_id = $1 AND id = ANY (sqlc.arg('ids')::uuid[]);

-- name: ListTeamSkillNames :many
SELECT id, name FROM skills WHERE team_id = $1 AND id = ANY (sqlc.arg('ids')::uuid[]);

-- name: ListTeamServerNames :many
SELECT id, name FROM mcp_servers WHERE team_id = $1 AND id = ANY (sqlc.arg('ids')::uuid[]);

-- Which of these runs the viewer may open: the rule GetRunVisible keeps.
-- name: ListVisibleRuns :many
SELECT r.id, r.session_id FROM runs r
WHERE r.team_id = sqlc.arg('team_id') AND r.id = ANY (sqlc.arg('ids')::uuid[])
  AND EXISTS (
    SELECT 1 FROM sessions s
    WHERE s.id = r.session_id
      AND (s.kind <> 'direct'
       OR sqlc.arg('moderator')::bool
       OR s.user_id = sqlc.arg('viewer')::uuid));

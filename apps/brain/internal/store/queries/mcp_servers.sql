-- name: CreateMCPServer :one
INSERT INTO mcp_servers (team_id, name, url, command, env, auth_secret_ref, bare, vars, egress)
VALUES (sqlc.arg('team_id'), sqlc.arg('name'), sqlc.narg('url'), sqlc.narg('command'), sqlc.arg('env'), sqlc.narg('auth_secret_ref'), sqlc.arg('bare'),
        COALESCE(sqlc.narg('vars')::jsonb, '{}'), COALESCE(sqlc.narg('egress')::jsonb, '[]'))
RETURNING *;

-- name: GetMCPServer :one
SELECT * FROM mcp_servers WHERE id = $1;

-- name: ListMCPServersByTeam :many
SELECT * FROM mcp_servers
WHERE team_id = sqlc.arg('team_id')
  AND strpos(lower(name), lower(sqlc.arg('q')::text)) > 0
  AND (NOT sqlc.arg('use_cursor')::bool
   OR (created_at, id) < (sqlc.arg('after_created_at')::timestamptz, sqlc.arg('after_id')::uuid))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg('page_size');

-- A server pointed somewhere else has not been discovered there, so a changed
-- transport clears discovered_at, and the last attempt with it: an error from
-- the old address says nothing about the new one. The tools stay until the next discovery
-- replaces them: an agent granted this server keeps what it had rather than
-- losing every tool to an edit.
-- name: UpdateMCPServer :one
UPDATE mcp_servers SET
    name            = sqlc.arg('name'),
    url             = sqlc.narg('url'),
    command         = sqlc.narg('command'),
    env             = sqlc.arg('env'),
    auth_secret_ref = sqlc.narg('auth_secret_ref'),
    bare            = sqlc.arg('bare'),
    vars            = COALESCE(sqlc.narg('vars')::jsonb, '{}'),
    egress          = COALESCE(sqlc.narg('egress')::jsonb, '[]'),
    discovered_at   = CASE
        WHEN url IS NOT DISTINCT FROM sqlc.narg('url')
         AND command IS NOT DISTINCT FROM sqlc.narg('command')::text[]
        THEN discovered_at
    END,
    last_discovery_error = CASE
        WHEN url IS NOT DISTINCT FROM sqlc.narg('url')
         AND command IS NOT DISTINCT FROM sqlc.narg('command')::text[]
        THEN last_discovery_error
    END,
    last_discovery_at = CASE
        WHEN url IS NOT DISTINCT FROM sqlc.narg('url')
         AND command IS NOT DISTINCT FROM sqlc.narg('command')::text[]
        THEN last_discovery_at
    END,
    updated_at      = now()
WHERE id = sqlc.arg('id')
RETURNING *;

-- name: DeleteMCPServer :exec
DELETE FROM mcp_servers WHERE id = $1;

-- Only the version that was discovered is marked: a server edited or deleted
-- while discovery ran matches no row, and the caller rolls its tools back.
-- The row lock this takes makes a concurrent edit wait for the commit.
-- name: MarkMCPServerDiscovered :execrows
UPDATE mcp_servers SET discovered_at = now(), last_discovery_at = now(), last_discovery_error = NULL
WHERE id = sqlc.arg('id') AND updated_at = sqlc.arg('updated_at');

-- The error is the sentence the caller was answered with, never more. Guarded
-- as a success is: a server edited while it was being discovered matches no
-- row, and the error, which belongs to the old address, is not kept.
-- name: RecordMCPServerDiscoveryFailure :execrows
UPDATE mcp_servers SET last_discovery_error = sqlc.arg('error')::text, last_discovery_at = now()
WHERE id = sqlc.arg('id') AND updated_at = sqlc.arg('updated_at');

-- Whether the server's own read-only and destructive hints are believed. Not
-- an edit of the server: updated_at is what a running discovery checks it
-- found the same server by, and trusting hints changes nothing it found.
-- name: SetServerTrustHints :execrows
UPDATE mcp_servers SET trust_hints = sqlc.arg('trust_hints')
WHERE id = sqlc.arg('id') AND team_id = sqlc.arg('team_id');

-- Whether the server's tools may show their own pages. Not an edit of the
-- server either, for the same reason as SetServerTrustHints.
-- name: SetServerApps :execrows
UPDATE mcp_servers SET apps = sqlc.arg('apps')
WHERE id = sqlc.arg('id') AND team_id = sqlc.arg('team_id');

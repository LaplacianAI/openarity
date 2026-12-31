-- +goose Up
-- Proven on the rows already there under a lock that lets writes through.
SET LOCAL lock_timeout = '3s';
ALTER TABLE agent_mcp_servers VALIDATE CONSTRAINT agent_mcp_servers_team_fkey;
ALTER TABLE agent_skills VALIDATE CONSTRAINT agent_skills_team_fkey;
ALTER TABLE bots VALIDATE CONSTRAINT bots_team_fkey;

-- +goose Down
-- Validating leaves nothing to undo; the keys go with the migration before.
SELECT 1;

-- +goose Up
SET LOCAL lock_timeout = '3s';

-- Whose requests an agent may use the team's MCP servers and sandbox for.
-- rbac.json grants it to its own roles after this; a role made by hand that
-- may approve its own calls is a member in all but name, and keeps its tools.
INSERT INTO permissions (name, description)
VALUES ('tool:use', 'Have agents use the team''s MCP servers and sandbox for you')
ON CONFLICT (name) DO NOTHING;
INSERT INTO role_permissions (role, action)
SELECT role, 'tool:use' FROM role_permissions WHERE action = 'approval:self'
ON CONFLICT DO NOTHING;

-- Who can use it: everyone, guests too; members; or admins alone. Constant
-- defaults, so no row is written. What a team has becomes its members'.
ALTER TABLE mcp_servers
    ADD COLUMN used_by text NOT NULL DEFAULT 'members',
    ADD CONSTRAINT mcp_servers_used_by_known CHECK (used_by IN ('everyone', 'members', 'admins'));
ALTER TABLE team_settings
    ADD COLUMN sandbox_used_by text NOT NULL DEFAULT 'members',
    ADD CONSTRAINT team_settings_sandbox_used_by_known CHECK (sandbox_used_by IN ('everyone', 'members', 'admins'));

-- A tool set apart from its server, by its name and not its row in
-- mcp_tools: that one goes when a discovery does not find the tool, and it
-- would come back as open as its server.
CREATE TABLE mcp_tool_access (
    mcp_server_id uuid NOT NULL REFERENCES mcp_servers (id) ON DELETE CASCADE,
    tool          text NOT NULL,
    used_by       text NOT NULL,
    PRIMARY KEY (mcp_server_id, tool),
    CONSTRAINT mcp_tool_access_tool_present CHECK (tool <> ''),
    CONSTRAINT mcp_tool_access_used_by_known CHECK (used_by IN ('everyone', 'members', 'admins'))
);

-- Whether someone may have agents use what a level names, in a team. The one
-- place it is decided. Levels are permissions, so a team's own roles have
-- them too, and team:settings holds the members' level as well: whoever may
-- use the more may use the less. Nobody, or someone not in the team, may use
-- what everyone may; a super admin may use everything, as they may do
-- everything else.
-- +goose StatementBegin
CREATE FUNCTION may_use(level text, team uuid, person uuid) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT level = 'everyone'
        OR EXISTS (SELECT 1 FROM users u WHERE u.id = person AND u.is_super_admin)
        OR EXISTS (
            SELECT 1 FROM team_members tm
            JOIN role_permissions rp ON rp.role = tm.role
            WHERE tm.team_id = team AND tm.user_id = person
              AND (rp.action = 'team:settings' OR (level = 'members' AND rp.action = 'tool:use')))
$$;
-- +goose StatementEnd

-- +goose Down
SET LOCAL lock_timeout = '3s';

DROP FUNCTION may_use(text, uuid, uuid);
DROP TABLE mcp_tool_access;
ALTER TABLE team_settings DROP COLUMN sandbox_used_by;
ALTER TABLE mcp_servers DROP COLUMN used_by;
DELETE FROM role_permissions WHERE action = 'tool:use';
DELETE FROM permissions WHERE name = 'tool:use';

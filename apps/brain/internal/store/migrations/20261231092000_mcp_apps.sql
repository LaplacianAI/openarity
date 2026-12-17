-- +goose Up
SET LOCAL lock_timeout = '3s';

-- MCP Apps (the io.modelcontextprotocol/ui extension): a tool may name a
-- page of its server's, a ui:// resource the dashboard frames, and say who
-- may call it, the model, the page, or both.

-- Off until an admin turns it on: a page is code the server's author wrote,
-- run beside the dashboard. With apps off, a tool's page is never read.
ALTER TABLE mcp_servers ADD COLUMN apps boolean NOT NULL DEFAULT false;

-- What discovery read from the tool's _meta.ui. NULL visibility is the
-- extension's default, both; a tool whose visibility leaves out 'model' is
-- never offered to a run.
ALTER TABLE mcp_tools
    ADD COLUMN ui_resource text,
    ADD COLUMN ui_visibility text[],
    ADD CONSTRAINT mcp_tools_ui_resource_shape CHECK (
        ui_resource IS NULL OR (ui_resource LIKE 'ui://%' AND octet_length(ui_resource) <= 2048)) NOT VALID,
    ADD CONSTRAINT mcp_tools_ui_visibility_known CHECK (
        ui_visibility IS NULL OR ui_visibility <@ ARRAY['model', 'app']::text[]) NOT VALID;

-- A page as a run's call read it, kept by its SHA-256 so the event that names
-- it draws the same page on every reload, however the server's changes. What
-- the page asks to reach is its event's, not the page's: the same bytes may
-- come with different requests. read_at is when an event last named it, kept
-- or read; a page no event has named for runtime.AppPagesKeep is deleted.
CREATE TABLE app_pages (
    team_id uuid NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    sha256  text NOT NULL,
    html    text NOT NULL,
    read_at timestamptz NOT NULL DEFAULT now(),

    PRIMARY KEY (team_id, sha256),
    CONSTRAINT app_pages_sha256_hex CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    CONSTRAINT app_pages_html_size CHECK (octet_length(html) <= 2097152)
);

CREATE INDEX app_pages_read_at_idx ON app_pages (read_at);

-- "Always in this conversation": the conversation's person's yes to an app
-- calling one tool of its server, for the rest of it. Only that person says
-- yes, so who said it is the session's user_id, and it goes with them.
CREATE TABLE app_grants (
    session_id    uuid NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    mcp_server_id uuid NOT NULL REFERENCES mcp_servers(id) ON DELETE CASCADE,
    tool          text NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),

    PRIMARY KEY (session_id, mcp_server_id, tool),
    CONSTRAINT app_grants_tool_size CHECK (tool <> '' AND octet_length(tool) <= 128)
);

CREATE INDEX app_grants_server_idx ON app_grants (mcp_server_id);

-- A run's call showing its tool's page (app), and a call that page made for
-- its person (app_called), on the conversation's stream. NOT VALID, as every
-- replacement of this check has been.
ALTER TABLE run_events DROP CONSTRAINT run_events_kind_known;
ALTER TABLE run_events ADD CONSTRAINT run_events_kind_known CHECK (kind IN (
    'started', 'resumed', 'step', 'tool_call', 'tool_result', 'usage',
    'tool_unavailable', 'finished', 'delegated', 'plan', 'proposed', 'text',
    'compacted', 'wrap_up', 'consumed', 'reasoning',
    'approval_requested', 'approval_decided', 'waiting', 'skipped', 'file_sent',
    'said', 'asked', 'answered', 'ui', 'reported', 'approval_prompted',
    'app', 'app_called')) NOT VALID;

-- +goose Down
SET LOCAL lock_timeout = '3s';

-- The apps shown, and the calls made through them, go; the tools' words
-- stay in their calls' results.
DELETE FROM run_events WHERE kind IN ('app', 'app_called');
ALTER TABLE run_events DROP CONSTRAINT run_events_kind_known;
ALTER TABLE run_events ADD CONSTRAINT run_events_kind_known CHECK (kind IN (
    'started', 'resumed', 'step', 'tool_call', 'tool_result', 'usage',
    'tool_unavailable', 'finished', 'delegated', 'plan', 'proposed', 'text',
    'compacted', 'wrap_up', 'consumed', 'reasoning',
    'approval_requested', 'approval_decided', 'waiting', 'skipped', 'file_sent',
    'said', 'asked', 'answered', 'ui', 'reported', 'approval_prompted')) NOT VALID;
DROP TABLE app_grants;
DROP TABLE app_pages;
ALTER TABLE mcp_tools
    DROP CONSTRAINT mcp_tools_ui_visibility_known,
    DROP CONSTRAINT mcp_tools_ui_resource_shape,
    DROP COLUMN ui_visibility,
    DROP COLUMN ui_resource;
ALTER TABLE mcp_servers DROP COLUMN apps;

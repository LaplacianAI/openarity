-- +goose Up
-- Proven on the rows already there under a lock that lets writes through.
SET LOCAL lock_timeout = '3s';
ALTER TABLE run_events VALIDATE CONSTRAINT run_events_kind_known;
ALTER TABLE mcp_tools VALIDATE CONSTRAINT mcp_tools_ui_resource_shape;
ALTER TABLE mcp_tools VALIDATE CONSTRAINT mcp_tools_ui_visibility_known;

-- +goose Down
-- Validating leaves nothing to undo; the constraints go with the migration before.
SELECT 1;

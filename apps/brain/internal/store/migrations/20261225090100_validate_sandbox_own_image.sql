-- +goose Up
-- Proven on the rows already there under a lock that lets writes through.
SET LOCAL lock_timeout = '3s';
ALTER TABLE team_settings VALIDATE CONSTRAINT team_settings_sandbox_room_image;
ALTER TABLE team_settings VALIDATE CONSTRAINT team_settings_sandbox_own_image;
ALTER TABLE team_settings VALIDATE CONSTRAINT team_settings_sandbox_own_image_length;
ALTER TABLE team_settings VALIDATE CONSTRAINT team_settings_sandbox_own_image_no_template;
ALTER TABLE e2b_templates VALIDATE CONSTRAINT e2b_templates_room_image;

-- +goose Down
-- Validating leaves nothing to undo; the constraints go with the migration before.
SELECT 1;

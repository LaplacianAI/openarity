-- +goose Up
SET LOCAL lock_timeout = '3s';

-- A team may start its rooms from an image of its own, built FROM one of the
-- brain's room images with whatever programs its skills call: room image
-- 'own', with the reference in sandbox_own_image. The reference is kept only
-- while the image is own, so switching back to lite or standard forgets it,
-- and a team's own E2B template (sandbox_template) is already its own image,
-- so the two never stand together. The API checks all three first; the table
-- holds them for two saves that cross. The CHECKs are added NOT VALID, so
-- adding them scans nothing under this lock; the next migration proves them
-- on the rows already there under one that lets writes through.
ALTER TABLE team_settings
    ADD COLUMN sandbox_own_image text,
    DROP CONSTRAINT team_settings_sandbox_room_image,
    ADD CONSTRAINT team_settings_sandbox_room_image CHECK (sandbox_room_image IN ('lite', 'standard', 'own')) NOT VALID,
    ADD CONSTRAINT team_settings_sandbox_own_image CHECK (
        (sandbox_room_image = 'own') = (sandbox_own_image IS NOT NULL)
    ) NOT VALID,
    ADD CONSTRAINT team_settings_sandbox_own_image_length CHECK (
        sandbox_own_image IS NULL OR length(sandbox_own_image) BETWEEN 1 AND 255
    ) NOT VALID,
    ADD CONSTRAINT team_settings_sandbox_own_image_no_template CHECK (
        sandbox_own_image IS NULL OR sandbox_template IS NULL
    ) NOT VALID;

-- An E2B team's own image is built into its account as a template, as the
-- brain's images are, named for the reference's hash.
ALTER TABLE e2b_templates
    DROP CONSTRAINT e2b_templates_room_image,
    ADD CONSTRAINT e2b_templates_room_image CHECK (room_image IN ('lite', 'standard', 'own')) NOT VALID;

-- +goose Down
SET LOCAL lock_timeout = '3s';

-- A team on its own image goes back to lite, the image it had before it could
-- choose one. The rows of templates built of own images are dropped: the
-- templates stay in the teams' E2B accounts, untracked.
DELETE FROM e2b_templates WHERE room_image = 'own';
ALTER TABLE e2b_templates
    DROP CONSTRAINT e2b_templates_room_image,
    ADD CONSTRAINT e2b_templates_room_image CHECK (room_image IN ('lite', 'standard'));

ALTER TABLE team_settings
    DROP CONSTRAINT team_settings_sandbox_own_image_no_template,
    DROP CONSTRAINT team_settings_sandbox_own_image_length,
    DROP CONSTRAINT team_settings_sandbox_own_image,
    DROP CONSTRAINT team_settings_sandbox_room_image;
UPDATE team_settings SET sandbox_room_image = 'lite' WHERE sandbox_room_image = 'own';
ALTER TABLE team_settings
    ADD CONSTRAINT team_settings_sandbox_room_image CHECK (sandbox_room_image IN ('lite', 'standard')),
    DROP COLUMN sandbox_own_image;

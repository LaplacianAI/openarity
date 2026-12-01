-- +goose Up
SET LOCAL lock_timeout = '3s';

-- The image a team's rooms start from, beside its sandbox provider: lite, the
-- image every room ran before this, or standard, lite with a browser and the
-- office tools. Every team starts on lite, so nothing changes until one picks
-- standard. The CHECK is validated at once: every row there is takes lite.
ALTER TABLE team_settings
    ADD COLUMN sandbox_room_image text NOT NULL DEFAULT 'lite',
    ADD CONSTRAINT team_settings_sandbox_room_image CHECK (sandbox_room_image IN ('lite', 'standard'));

-- An E2B team's templates are built of one image or the other, and a room
-- waiting for a new release's template of its image falls back only to an
-- older one of the same image: never a standard room to a lite template.
ALTER TABLE e2b_templates
    ADD COLUMN room_image text NOT NULL DEFAULT 'lite',
    ADD CONSTRAINT e2b_templates_room_image CHECK (room_image IN ('lite', 'standard'));

-- +goose Down
SET LOCAL lock_timeout = '3s';

ALTER TABLE e2b_templates DROP COLUMN room_image;
ALTER TABLE team_settings DROP COLUMN sandbox_room_image;

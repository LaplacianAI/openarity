-- +goose Up
SET LOCAL lock_timeout = '3s';

-- The image a team's rooms start from, beside its sandbox provider: lite, the
-- image every room ran before this, or standard, lite with a browser and the
-- office tools. Every team starts on lite, so nothing changes until one picks
-- standard. The CHECKs are validated at once: every row there is takes lite.
--
-- Standard needs a workspace of at least 768 MB, sandbox.MinMemoryMBStandard
-- in Go, which the API checks first. Two saves can cross between that check's
-- read and the upsert (one choosing standard, one shrinking the size), so the
-- table refuses the pair as well; a null size is the provider's own.
ALTER TABLE team_settings
    ADD COLUMN sandbox_room_image text NOT NULL DEFAULT 'lite',
    ADD CONSTRAINT team_settings_sandbox_room_image CHECK (sandbox_room_image IN ('lite', 'standard')),
    ADD CONSTRAINT team_settings_sandbox_room_image_memory CHECK (
        sandbox_room_image <> 'standard'
        OR sandbox_workspace_memory_mb IS NULL
        OR sandbox_workspace_memory_mb >= 768
    );

-- An E2B team's templates are built of one image or the other, and a room
-- waiting for a new release's template of its image falls back only to an
-- older one of the same image: never a standard room to a lite template.
ALTER TABLE e2b_templates
    ADD COLUMN room_image text NOT NULL DEFAULT 'lite',
    ADD CONSTRAINT e2b_templates_room_image CHECK (room_image IN ('lite', 'standard'));

-- +goose Down
SET LOCAL lock_timeout = '3s';

ALTER TABLE e2b_templates
    DROP CONSTRAINT e2b_templates_room_image,
    DROP COLUMN room_image;
ALTER TABLE team_settings
    DROP CONSTRAINT team_settings_sandbox_room_image_memory,
    DROP CONSTRAINT team_settings_sandbox_room_image,
    DROP COLUMN sandbox_room_image;

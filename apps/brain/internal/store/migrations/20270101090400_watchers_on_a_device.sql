-- +goose Up
SET LOCAL lock_timeout = '3s';

-- A watcher of a window or a folder on a person's device. The device looks, as
-- only it can, and says what it found; the brain keeps what to look for and
-- begins the run there. place is what it looks at, in the device's own words: an
-- app's name, a folder. once is one that ends as it finds what it looks for.
-- Proven, and indexed, in the next migration.
ALTER TABLE watchers
    ADD COLUMN device_id uuid,
    ADD COLUMN place text,
    ADD COLUMN once boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT watchers_device_fkey FOREIGN KEY (device_id)
        REFERENCES devices (id) ON DELETE SET NULL NOT VALID,
    ADD CONSTRAINT watchers_place_bounded CHECK (length(place) BETWEEN 1 AND 500) NOT VALID,
    ADD CONSTRAINT watchers_on_a_device CHECK (
        (source IN ('window', 'folder')) = (target = 'device') AND
        (source IN ('window', 'folder')) = (place IS NOT NULL) AND
        (device_id IS NULL OR target = 'device')) NOT VALID;

ALTER TABLE watchers DROP CONSTRAINT watchers_source_known;
ALTER TABLE watchers ADD CONSTRAINT watchers_source_known
    CHECK (source IN ('web_page', 'feed', 'webhook', 'window', 'folder')) NOT VALID;
ALTER TABLE watchers DROP CONSTRAINT watchers_target_known;
ALTER TABLE watchers ADD CONSTRAINT watchers_target_known
    CHECK (target IN ('own', 'chat', 'channel', 'direct', 'device')) NOT VALID;
ALTER TABLE watchers DROP CONSTRAINT watchers_paused_reason_known;
ALTER TABLE watchers ADD CONSTRAINT watchers_paused_reason_known CHECK (paused_reason IN
    ('by_person', 'failing', 'maker_cannot_run', 'maker_gone', 'no_agent', 'device_gone', 'found')) NOT VALID;
-- As it was, and one on a device has an interval, and neither a hook nor an address.
ALTER TABLE watchers DROP CONSTRAINT watchers_source_shape;
ALTER TABLE watchers ADD CONSTRAINT watchers_source_shape CHECK (
    (source = 'webhook') = (hook_id IS NOT NULL) AND
    (source IN ('web_page', 'feed') OR target_id IS NULL) AND
    (source NOT IN ('web_page', 'feed') OR status = 'deleted' OR target_id IS NOT NULL) AND
    (source = 'webhook') = (every_seconds IS NULL) AND
    (selector IS NULL OR source = 'web_page')) NOT VALID;

-- A device signed out looks no more either.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION devices_pause_schedules() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    UPDATE schedules
    SET status = 'paused', paused_reason = 'device_gone', next_fire_at = NULL, retry_at = NULL, updated_at = now()
    WHERE device_id = NEW.id AND status = 'active';
    UPDATE watchers
    SET status = 'paused', paused_reason = 'device_gone', updated_at = now()
    WHERE device_id = NEW.id AND status = 'active';
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose Down
SET LOCAL lock_timeout = '3s';

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION devices_pause_schedules() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    UPDATE schedules
    SET status = 'paused', paused_reason = 'device_gone', next_fire_at = NULL, retry_at = NULL, updated_at = now()
    WHERE device_id = NEW.id AND status = 'active';
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- The brain before this knows no such source, so they go, with the conversations
-- of their own, which hold nothing: their runs are in the chat on the device.
DELETE FROM sessions USING watchers WHERE sessions.watcher_id = watchers.id AND watchers.target = 'device';
DELETE FROM watchers WHERE target = 'device';
ALTER TABLE watchers DROP CONSTRAINT watchers_source_shape;
ALTER TABLE watchers ADD CONSTRAINT watchers_source_shape CHECK (
    (source = 'webhook') = (hook_id IS NOT NULL) AND
    (source <> 'webhook' OR target_id IS NULL) AND
    (source = 'webhook' OR status = 'deleted' OR target_id IS NOT NULL) AND
    (source = 'webhook') = (every_seconds IS NULL) AND
    (selector IS NULL OR source = 'web_page')) NOT VALID;
ALTER TABLE watchers DROP CONSTRAINT watchers_paused_reason_known;
ALTER TABLE watchers ADD CONSTRAINT watchers_paused_reason_known CHECK (paused_reason IN
    ('by_person', 'failing', 'maker_cannot_run', 'maker_gone', 'no_agent')) NOT VALID;
ALTER TABLE watchers DROP CONSTRAINT watchers_target_known;
ALTER TABLE watchers ADD CONSTRAINT watchers_target_known
    CHECK (target IN ('own', 'chat', 'channel', 'direct')) NOT VALID;
ALTER TABLE watchers DROP CONSTRAINT watchers_source_known;
ALTER TABLE watchers ADD CONSTRAINT watchers_source_known
    CHECK (source IN ('web_page', 'feed', 'webhook')) NOT VALID;
ALTER TABLE watchers DROP COLUMN once, DROP COLUMN place, DROP COLUMN device_id;

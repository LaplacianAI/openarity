-- +goose Up
SET LOCAL lock_timeout = '3s';

-- The device a schedule is done on, for one whose target is device: its maker's,
-- which says when it is time, and which the run may work. NULL is every other
-- one, and one whose device's row is gone: its target still says that nothing
-- else may begin it. Proven, and indexed, in the next migration.
ALTER TABLE schedules
    ADD COLUMN device_id uuid,
    ADD CONSTRAINT schedules_device_fkey FOREIGN KEY (device_id)
        REFERENCES devices (id) ON DELETE SET NULL NOT VALID,
    ADD CONSTRAINT schedules_device_is_target CHECK (device_id IS NULL OR target = 'device') NOT VALID;

ALTER TABLE schedules DROP CONSTRAINT schedules_target_known;
ALTER TABLE schedules ADD CONSTRAINT schedules_target_known
    CHECK (target IN ('own', 'chat', 'channel', 'direct', 'device')) NOT VALID;
ALTER TABLE schedules DROP CONSTRAINT schedules_paused_reason_known;
ALTER TABLE schedules ADD CONSTRAINT schedules_paused_reason_known CHECK (paused_reason IN
    ('by_person', 'failing', 'maker_cannot_run', 'maker_gone', 'no_agent', 'device_gone')) NOT VALID;

-- One on a device answers in its person's chat there, as one in a chat does.
-- chatOrOpen in internal/triggers has the same list.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION trigger_chat(own uuid, target text) RETURNS uuid
LANGUAGE sql STABLE AS $$
    SELECT c.id FROM sessions t
    JOIN sessions c ON c.channel_id = t.channel_id AND c.provider_ref = t.provider_ref
                   AND c.status = 'open' AND c.schedule_id IS NULL AND c.watcher_id IS NULL
    WHERE t.id = own AND target IN ('chat', 'direct', 'channel', 'device')
$$;
-- +goose StatementEnd

-- A time that its person did not want, which they said on the device.
ALTER TABLE schedule_fires DROP CONSTRAINT schedule_fires_outcome_known;
ALTER TABLE schedule_fires ADD CONSTRAINT schedule_fires_outcome_known CHECK (outcome IN (
    'started', 'late', 'catch_up', 'missed', 'skipped_busy', 'skipped_cap', 'skipped_maker',
    'skipped_target', 'skipped_person', 'silent', 'answered', 'failed', 'cancelled')) NOT VALID;

-- A device signed out, whoever does it, says no more when it is time. What makes
-- a schedule active, or begins one, holds the device first (HoldLinkedDevice), so
-- this waits for it and then sees it. What holds a schedule first holds one that
-- is not active, which this passes by.
-- +goose StatementBegin
CREATE FUNCTION devices_pause_schedules() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    UPDATE schedules
    SET status = 'paused', paused_reason = 'device_gone', next_fire_at = NULL, retry_at = NULL, updated_at = now()
    WHERE device_id = NEW.id AND status = 'active';
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER devices_pause_schedules
    AFTER UPDATE OF signed_out_at ON devices
    FOR EACH ROW WHEN (OLD.signed_out_at IS NULL AND NEW.signed_out_at IS NOT NULL)
    EXECUTE FUNCTION devices_pause_schedules();

-- +goose Down
SET LOCAL lock_timeout = '3s';

DROP TRIGGER devices_pause_schedules ON devices;
DROP FUNCTION devices_pause_schedules();
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION trigger_chat(own uuid, target text) RETURNS uuid
LANGUAGE sql STABLE AS $$
    SELECT c.id FROM sessions t
    JOIN sessions c ON c.channel_id = t.channel_id AND c.provider_ref = t.provider_ref
                   AND c.status = 'open' AND c.schedule_id IS NULL AND c.watcher_id IS NULL
    WHERE t.id = own AND target IN ('chat', 'direct', 'channel')
$$;
-- +goose StatementEnd

-- The brain before this would begin one on a device by itself, in the cloud. So
-- they are paused, and answer in a conversation of their own if resumed.
UPDATE schedules
SET target = 'own', target_label = '', device_id = NULL,
    paused_reason = CASE WHEN status IN ('active', 'paused') THEN 'by_person' END,
    status = CASE WHEN status = 'active' THEN 'paused' ELSE status END,
    next_fire_at = NULL, retry_at = NULL
WHERE target = 'device';
UPDATE schedule_fires SET outcome = 'missed' WHERE outcome = 'skipped_person';
ALTER TABLE schedule_fires DROP CONSTRAINT schedule_fires_outcome_known;
ALTER TABLE schedule_fires ADD CONSTRAINT schedule_fires_outcome_known CHECK (outcome IN (
    'started', 'late', 'catch_up', 'missed', 'skipped_busy', 'skipped_cap', 'skipped_maker',
    'skipped_target', 'silent', 'answered', 'failed', 'cancelled')) NOT VALID;
ALTER TABLE schedules DROP CONSTRAINT schedules_paused_reason_known;
ALTER TABLE schedules ADD CONSTRAINT schedules_paused_reason_known CHECK (paused_reason IN
    ('by_person', 'failing', 'maker_cannot_run', 'maker_gone', 'no_agent')) NOT VALID;
ALTER TABLE schedules DROP CONSTRAINT schedules_target_known;
ALTER TABLE schedules ADD CONSTRAINT schedules_target_known
    CHECK (target IN ('own', 'chat', 'channel', 'direct')) NOT VALID;
ALTER TABLE schedules DROP COLUMN device_id;

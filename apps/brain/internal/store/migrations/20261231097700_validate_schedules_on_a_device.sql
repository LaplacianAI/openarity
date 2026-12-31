-- +goose Up
SET LOCAL lock_timeout = '3s';

ALTER TABLE schedules VALIDATE CONSTRAINT schedules_device_fkey;
ALTER TABLE schedules VALIDATE CONSTRAINT schedules_device_is_target;
ALTER TABLE schedules VALIDATE CONSTRAINT schedules_target_known;
ALTER TABLE schedules VALIDATE CONSTRAINT schedules_paused_reason_known;

-- What a device asks for, and what its deletion looks for.
CREATE INDEX schedules_of_device ON schedules (device_id) WHERE device_id IS NOT NULL;

-- +goose Down
SET LOCAL lock_timeout = '3s';

DROP INDEX schedules_of_device;

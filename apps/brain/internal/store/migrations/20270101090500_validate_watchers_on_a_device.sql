-- +goose Up
SET LOCAL lock_timeout = '3s';

ALTER TABLE watchers VALIDATE CONSTRAINT watchers_device_fkey;
ALTER TABLE watchers VALIDATE CONSTRAINT watchers_place_bounded;
ALTER TABLE watchers VALIDATE CONSTRAINT watchers_on_a_device;
ALTER TABLE watchers VALIDATE CONSTRAINT watchers_source_known;
ALTER TABLE watchers VALIDATE CONSTRAINT watchers_target_known;
ALTER TABLE watchers VALIDATE CONSTRAINT watchers_paused_reason_known;
ALTER TABLE watchers VALIDATE CONSTRAINT watchers_source_shape;

CREATE INDEX watchers_of_device ON watchers (device_id) WHERE device_id IS NOT NULL;

-- +goose Down
SET LOCAL lock_timeout = '3s';

DROP INDEX watchers_of_device;

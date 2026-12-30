-- +goose Up
SET LOCAL lock_timeout = '3s';

-- The model that does the quick steps on people's computers before a channel's
-- agents are asked, as the model gateway names it. NULL is none. Only the
-- team's app has computers to work.
ALTER TABLE channels
    ADD COLUMN fast_model text,
    ADD CONSTRAINT channels_fast_model_shaped CHECK (
        fast_model IS NULL OR (provider = 'device' AND btrim(fast_model) <> '' AND length(fast_model) <= 200)
    ) NOT VALID;

-- +goose Down
SET LOCAL lock_timeout = '3s';

ALTER TABLE channels DROP COLUMN fast_model;

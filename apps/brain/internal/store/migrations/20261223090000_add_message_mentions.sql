-- +goose Up
SET LOCAL lock_timeout = '3s';

-- How a message's mentions are shown to a model: each as the text names
-- them (token), with the person's name and the handle shown for them, so a
-- model reads "Dharshini (@55293492875486)" and never a phone number. The
-- text itself stays exactly as it was sent. A constant default is metadata
-- only, so no row is rewritten.
ALTER TABLE messages ADD COLUMN mentions jsonb NOT NULL DEFAULT '[]';

-- +goose Down
SET LOCAL lock_timeout = '3s';

ALTER TABLE messages DROP COLUMN mentions;

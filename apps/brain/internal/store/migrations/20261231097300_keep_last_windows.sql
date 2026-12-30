-- +goose Up
SET LOCAL lock_timeout = '3s';

-- The window that a look showed: the line with its app and its title, which may
-- have notes of the app before it. NULL where no window came.
-- +goose StatementBegin
CREATE FUNCTION window_of(screen text) RETURNS text
LANGUAGE sql IMMUTABLE AS $$ SELECT substring(screen from '(?n)^App: .*$') $$;
-- +goose StatementEnd

-- What a person says next is often about a window that they had a moment ago:
-- "now draw it there", "put these numbers in". So as a run ends, the last look
-- at each of the last few windows stays for the next runs of the same chat, and
-- the last one with a picture, where that is another: a later look without one
-- says nothing of how it looked. A job deletes them some minutes later
-- (ForgetLooks). Of a computer that was signed out nothing stays.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION runs_forget_looks() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM looks WHERE run_id = NEW.id AND id NOT IN (
        WITH seen AS (
            SELECT l.id, l.at, l.picture IS NOT NULL AS pictured, window_of(l.screen) AS win
            FROM looks l JOIN devices d ON d.id = NEW.device_id AND d.signed_out_at IS NULL
            WHERE l.run_id = NEW.id AND l.state = 'answered' AND l.read AND window_of(l.screen) IS NOT NULL
        ), last AS (
            SELECT win, max(seen.at) AS seen_at, max(seen.at) FILTER (WHERE pictured) AS pictured_at
            FROM seen GROUP BY win ORDER BY max(seen.at) DESC LIMIT 3
        )
        SELECT seen.id FROM seen JOIN last ON last.win = seen.win WHERE seen.at IN (last.seen_at, last.pictured_at));
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- What a run at work was shown goes as that ends, which signing out has it do.
-- +goose StatementBegin
CREATE FUNCTION devices_forget_looks() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM looks USING runs
    WHERE runs.id = looks.run_id AND runs.device_id = NEW.id AND runs.finished_at IS NOT NULL;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER devices_forget_looks
    AFTER UPDATE OF signed_out_at ON devices
    FOR EACH ROW WHEN (OLD.signed_out_at IS NULL AND NEW.signed_out_at IS NOT NULL)
    EXECUTE FUNCTION devices_forget_looks();

-- +goose Down
SET LOCAL lock_timeout = '3s';

DROP TRIGGER devices_forget_looks ON devices;
DROP FUNCTION devices_forget_looks();
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION runs_forget_looks() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM looks WHERE run_id = NEW.id;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
DROP FUNCTION window_of(text);
DELETE FROM looks USING runs WHERE runs.id = looks.run_id AND runs.finished_at IS NOT NULL;

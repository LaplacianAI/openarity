-- +goose Up
SET LOCAL lock_timeout = '3s';

-- What a person says next is often about a window that they had a moment ago:
-- "now draw it there", "put these numbers in". So as a run ends, the last look
-- at each of the last few windows stays, with its picture, for the next runs of
-- the same chat. A job deletes them some minutes later (ForgetLooks). A window
-- goes by the first line of its words, which has its app and its title. Of a
-- computer that was signed out nothing stays.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION runs_forget_looks() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM looks WHERE run_id = NEW.id AND id NOT IN (
        SELECT last.id FROM (
            SELECT DISTINCT ON (split_part(screen, E'\n', 1)) id, at FROM looks
            WHERE run_id = NEW.id AND state = 'answered' AND read AND screen IS NOT NULL
              AND EXISTS (SELECT 1 FROM devices d WHERE d.id = NEW.device_id AND d.signed_out_at IS NULL)
            ORDER BY split_part(screen, E'\n', 1), at DESC
        ) last ORDER BY last.at DESC LIMIT 3);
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

-- The job finds by this what is old enough.
CREATE INDEX looks_at_idx ON looks (at);

-- +goose Down
SET LOCAL lock_timeout = '3s';

DROP INDEX looks_at_idx;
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
DELETE FROM looks USING runs WHERE runs.id = looks.run_id AND runs.finished_at IS NOT NULL;

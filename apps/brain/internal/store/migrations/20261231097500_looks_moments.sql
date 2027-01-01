-- +goose Up
SET LOCAL lock_timeout = '3s';

-- How a window looked at times before a look, as the run asked for them: JPEGs
-- as its person's device kept them, each with the time that the device tells it
-- by. They are here and nowhere else.
ALTER TABLE looks
    ADD COLUMN moments_at text[] NOT NULL DEFAULT '{}',
    ADD COLUMN moments bytea[] NOT NULL DEFAULT '{}',
    ADD CONSTRAINT looks_moments_told CHECK (cardinality(moments_at) = cardinality(moments));

-- Nothing reads them once the run is over (MomentsOfLook). So they go as it ends,
-- also those of a look that stays for its window (runs_forget_looks).
-- +goose StatementBegin
CREATE FUNCTION runs_forget_moments() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    UPDATE looks SET moments_at = '{}', moments = '{}' WHERE run_id = NEW.id AND cardinality(moments) > 0;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER runs_forget_moments
    AFTER UPDATE OF finished_at ON runs
    FOR EACH ROW WHEN (OLD.finished_at IS NULL AND NEW.finished_at IS NOT NULL)
    EXECUTE FUNCTION runs_forget_moments();

-- +goose Down
SET LOCAL lock_timeout = '3s';

DROP TRIGGER runs_forget_moments ON runs;
DROP FUNCTION runs_forget_moments();
ALTER TABLE looks
    DROP CONSTRAINT looks_moments_told,
    DROP COLUMN moments,
    DROP COLUMN moments_at;

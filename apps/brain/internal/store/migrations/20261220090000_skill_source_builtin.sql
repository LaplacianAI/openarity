-- +goose Up
SET LOCAL lock_timeout = '3s';

-- A skill the brain ships, added by importing builtin:<name>. Its ref is that
-- source and its sha the shipped version's hash, so skills_source_recorded
-- holds for it as for any import. Every existing row passes the wider CHECK.
ALTER TABLE skills
    DROP CONSTRAINT skills_source_known,
    ADD CONSTRAINT skills_source_known CHECK (source IN ('upload', 'github', 'url', 'builtin'));

-- +goose Down
SET LOCAL lock_timeout = '3s';

-- A built-in skill stays, as the team's own: it keeps its text and files and
-- loses only its origin, as an upload over an import does.
UPDATE skills SET source = 'upload', source_ref = NULL, source_sha = NULL
WHERE source = 'builtin';
ALTER TABLE skills
    DROP CONSTRAINT skills_source_known,
    ADD CONSTRAINT skills_source_known CHECK (source IN ('upload', 'github', 'url'));

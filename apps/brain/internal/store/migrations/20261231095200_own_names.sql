-- +goose Up
-- Someone who signs in has the name their provider gives, or one they chose:
-- which of the two decides whether the next sign-in may change it. False for
-- those a channel let in, who never sign in: an admin names them. A default
-- that is constant rewrites no row.
SET LOCAL lock_timeout = '3s';
ALTER TABLE users ADD COLUMN name_chosen boolean NOT NULL DEFAULT false;

-- +goose Down
-- The names stay: an older brain reads them as an account's and changes none.
SET LOCAL lock_timeout = '3s';
ALTER TABLE users DROP COLUMN name_chosen;

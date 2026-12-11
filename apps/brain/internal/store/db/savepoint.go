package db

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Savepoint marks a point in the transaction that RollbackToSavepoint goes
// back to, letting go of every lock taken since; ReleaseSavepoint keeps them
// and forgets the mark. Written by hand beside the generated code, which
// sqlc leaves alone: a savepoint's name is an identifier, not a parameter.
func (q *Queries) Savepoint(ctx context.Context, name string) error {
	_, err := q.db.Exec(ctx, "SAVEPOINT "+pgx.Identifier{name}.Sanitize())
	return err
}

// RollbackToSavepoint undoes the transaction back to the named mark.
func (q *Queries) RollbackToSavepoint(ctx context.Context, name string) error {
	_, err := q.db.Exec(ctx, "ROLLBACK TO SAVEPOINT "+pgx.Identifier{name}.Sanitize())
	return err
}

// ReleaseSavepoint forgets the named mark, keeping what was done since.
func (q *Queries) ReleaseSavepoint(ctx context.Context, name string) error {
	_, err := q.db.Exec(ctx, "RELEASE SAVEPOINT "+pgx.Identifier{name}.Sanitize())
	return err
}

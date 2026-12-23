package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// SignOutDevice makes a device's key no one's, then stops what was begun on
// it: a lost computer's orders do not go on. The key goes first and commits
// alone, so a run that cannot be stopped never keeps it alive.
// pgx.ErrNoRows is no such device to sign out. Any other error with a device
// beside it is a device signed out, some of whose runs were not asked.
func (s *Store) SignOutDevice(ctx context.Context, arg db.MarkDeviceSignedOutParams) (db.Device, error) {
	d, err := s.MarkDeviceSignedOut(ctx, arg)
	if err != nil {
		return db.Device{}, err
	}
	return d, s.StopSignedOutDevice(ctx, d.ID)
}

// StopSignedOutDevice asks each run begun on a signed-out device to stop, as
// a cancel asks; one that ended meanwhile needs none. On a device still
// linked it does nothing. Whoever stores words said on a device calls it
// after, too: a sign-out that went between their key being read and the words
// being stored could not see what they began.
func (s *Store) StopSignedOutDevice(ctx context.Context, device uuid.UUID) error {
	// Whoever asked may be gone, as a device signing itself out is: what it
	// began is stopped all the same.
	ctx = context.WithoutCancel(ctx)
	runs, err := s.ListSignedOutDeviceRuns(ctx, device)
	if err != nil {
		return fmt.Errorf("reading what was begun on device %s: %w", device, err)
	}
	var failed []error
	for _, id := range runs {
		if _, err := s.RequestRunCancel(ctx, id); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			failed = append(failed, fmt.Errorf("stopping run %s: %w", id, err))
		}
	}
	return errors.Join(failed...)
}

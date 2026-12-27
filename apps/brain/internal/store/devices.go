package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// SignOutDevice makes a device's key no one's, then stops what goes on with
// words said on it: a lost computer's orders do not go on. The key goes first
// and commits alone, so a run that cannot be stopped never keeps it alive.
// pgx.ErrNoRows is no such device to sign out. db.ErrStopPartWay is one that
// is signed out, and not all of its work was asked to stop.
func (s *Store) SignOutDevice(ctx context.Context, arg db.MarkDeviceSignedOutParams) (db.Device, error) {
	d, err := s.MarkDeviceSignedOut(ctx, arg)
	if err != nil {
		return db.Device{}, err
	}
	return d, s.StopSignedOutDevice(ctx, d.ID)
}

// StopSignedOutDevice asks all that goes on with words said on a signed-out
// device to stop: each run that took some, or will, and each chain such a run
// handed its work on in, which hands on nothing more. It looks again until it
// finds nothing new, as a run that ends meanwhile may have started another.
// On a device still linked it does nothing. Whoever stores words said on a
// device calls it after, too: a sign-out that went between their key being
// read and the words being stored could not see what they began.
func (s *Store) StopSignedOutDevice(ctx context.Context, device uuid.UUID) error {
	// Whoever asked may be gone, as a device signing itself out is: what it
	// began is stopped all the same.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.stopTimeout())
	defer cancel()
	var failed []error
	asked := map[uuid.UUID]bool{}
	for {
		work, err := s.ListSignedOutDeviceWork(ctx, device)
		if err != nil {
			return errors.Join(append(failed, fmt.Errorf("%w: reading what goes on for device %s: %w", db.ErrStopPartWay, device, err))...)
		}
		found := false
		for _, one := range work {
			if asked[one.ID] {
				continue // it failed, and is said to have
			}
			asked[one.ID], found = true, true
			if err := s.stopWork(ctx, one); err != nil {
				failed = append(failed, fmt.Errorf("%w: %w", db.ErrStopPartWay, err))
			}
		}
		if !found {
			return errors.Join(failed...)
		}
	}
}

// stopWork asks one run to stop, as a cancel asks, or one chain, as its Stop
// does. One that ended meanwhile needs neither.
func (s *Store) stopWork(ctx context.Context, one db.ListSignedOutDeviceWorkRow) error {
	if one.IsChain {
		if _, err := s.StopChainRuns(ctx, one.ID, one.By, one.Who); err != nil && !errors.Is(err, db.ErrChainIdle) {
			return fmt.Errorf("stopping chain %s: %w", one.ID, err)
		}
		return nil
	}
	if _, err := s.RequestRunCancel(ctx, one.ID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("stopping run %s: %w", one.ID, err)
	}
	return nil
}

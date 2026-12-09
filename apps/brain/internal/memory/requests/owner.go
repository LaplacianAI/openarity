package requests

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// What both phases read of an owner: their memories and those waiting,
// the day a memory is held to, and whether a person may keep their own.

// ownerLists reads an owner's memories; the store does, and a transaction.
type ownerLists interface {
	ListOwnerActiveMemories(ctx context.Context, arg db.ListOwnerActiveMemoriesParams) ([]db.ListOwnerActiveMemoriesRow, error)
	ListOwnerWaitingMemories(ctx context.Context, arg db.ListOwnerWaitingMemoriesParams) ([]db.ListOwnerWaitingMemoriesRow, error)
}

// lists is an owner's memories that hold today, newest first, and those
// proposed for it and waiting for approval.
func (s *Sorter) lists(ctx context.Context, r ownerLists, team uuid.UUID, owner memory.Owner, set db.GetMemorySortSettingsRow) ([]db.ListOwnerActiveMemoriesRow, []db.ListOwnerWaitingMemoriesRow, error) {
	active, err := s.active(ctx, r, team, owner, set)
	if err != nil {
		return nil, nil, err
	}
	waiting, err := s.waiting(ctx, r, team, owner, set)
	return active, waiting, err
}

// active is an owner's memories that hold today, newest first.
func (s *Sorter) active(ctx context.Context, r ownerLists, team uuid.UUID, owner memory.Owner, set db.GetMemorySortSettingsRow) ([]db.ListOwnerActiveMemoriesRow, error) {
	agentID, sessionID, userID := owner.IDs()
	rows, err := r.ListOwnerActiveMemories(ctx, db.ListOwnerActiveMemoriesParams{
		TeamID: team, Scope: string(owner.Scope), AgentID: agentID, SessionID: sessionID, UserID: userID,
		Today: dateOf(heldDay(s.now(), set.Timezone)), PageSize: set.MaxPerOwner,
	})
	if err != nil {
		return nil, fmt.Errorf("reading the owner's memories: %w", err)
	}
	return rows, nil
}

// waiting is the new memories proposed for an owner, waiting for approval,
// that would hold today, newest first. A person's own memory is kept, never
// proposed, so none waits for one.
func (s *Sorter) waiting(ctx context.Context, r ownerLists, team uuid.UUID, owner memory.Owner, set db.GetMemorySortSettingsRow) ([]db.ListOwnerWaitingMemoriesRow, error) {
	if owner.Scope == memory.User {
		return nil, nil
	}
	agentID, sessionID, _ := owner.IDs()
	rows, err := r.ListOwnerWaitingMemories(ctx, db.ListOwnerWaitingMemoriesParams{
		TeamID: team, Scope: string(owner.Scope), AgentID: agentID, SessionID: sessionID,
		Today: dateOf(heldDay(s.now(), set.Timezone)), PageSize: set.MaxPerOwner,
	})
	if err != nil {
		return nil, fmt.Errorf("reading the owner's memories waiting for approval: %w", err)
	}
	return rows, nil
}

// heldDay is the day a memory's last day is held to while it is sorted: the
// team's, or UTC's, which memories are read by, whichever is later. A last
// day before it has passed.
func heldDay(now time.Time, zoneName string) string {
	day := now.In(zone(zoneName)).Format(time.DateOnly)
	if utc := now.UTC().Format(time.DateOnly); utc > day {
		day = utc
	}
	return day
}

// dateOf is a day as the store reads it.
func dateOf(day string) pgtype.Date {
	t, _ := time.Parse(time.DateOnly, day)
	return pgtype.Date{Time: t, Valid: true}
}

// memberMay asks whether a member may do something; the store does, and a
// transaction.
type memberMay interface {
	MemberMay(ctx context.Context, arg db.MemberMayParams) (bool, error)
}

// mayKeep is whether the person who asked may keep a memory of their own,
// as they may write one by hand: a guest, or someone who has left, may not.
func mayKeep(ctx context.Context, r memberMay, team, user uuid.UUID) (bool, error) {
	may, err := r.MemberMay(ctx, db.MemberMayParams{TeamID: team, UserID: user, Action: memory.WriteAction})
	if err != nil {
		return false, fmt.Errorf("checking the person may keep a memory: %w", err)
	}
	return may, nil
}

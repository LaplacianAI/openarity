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

// ownerLists reads an owner's memories, from the store or from a
// transaction. Sort and settle each read through it, each on the day heldDay
// gives for its own reading of the clock.
type ownerLists interface {
	ListOwnerActiveMemories(ctx context.Context, arg db.ListOwnerActiveMemoriesParams) ([]db.ListOwnerActiveMemoriesRow, error)
	ListOwnerWaitingMemories(ctx context.Context, arg db.ListOwnerWaitingMemoriesParams) ([]db.ListOwnerWaitingMemoriesRow, error)
}

// lists is an owner's memories that hold on day, newest first, and those
// proposed for it and waiting for approval.
func lists(ctx context.Context, r ownerLists, team uuid.UUID, owner memory.Owner, set db.GetMemorySortSettingsRow, day string) ([]db.ListOwnerActiveMemoriesRow, []db.ListOwnerWaitingMemoriesRow, error) {
	active, err := activeOn(ctx, r, team, owner, set, day)
	if err != nil {
		return nil, nil, err
	}
	waiting, err := waitingOn(ctx, r, team, owner, set, day)
	return active, waiting, err
}

// activeOn is an owner's memories that hold on day, newest first.
func activeOn(ctx context.Context, r ownerLists, team uuid.UUID, owner memory.Owner, set db.GetMemorySortSettingsRow, day string) ([]db.ListOwnerActiveMemoriesRow, error) {
	agentID, sessionID, userID := owner.IDs()
	rows, err := r.ListOwnerActiveMemories(ctx, db.ListOwnerActiveMemoriesParams{
		TeamID: team, Scope: string(owner.Scope), AgentID: agentID, SessionID: sessionID, UserID: userID,
		Today: dateOf(day), PageSize: set.MaxPerOwner,
	})
	if err != nil {
		return nil, fmt.Errorf("reading the owner's memories: %w", err)
	}
	return rows, nil
}

// waitingOn is the new memories proposed for an owner, waiting for approval,
// that would hold on day, newest first. A person's own memory is kept, never
// proposed, so none waits for one.
func waitingOn(ctx context.Context, r ownerLists, team uuid.UUID, owner memory.Owner, set db.GetMemorySortSettingsRow, day string) ([]db.ListOwnerWaitingMemoriesRow, error) {
	if owner.Scope == memory.User {
		return nil, nil
	}
	agentID, sessionID, _ := owner.IDs()
	rows, err := r.ListOwnerWaitingMemories(ctx, db.ListOwnerWaitingMemoriesParams{
		TeamID: team, Scope: string(owner.Scope), AgentID: agentID, SessionID: sessionID,
		Today: dateOf(day), PageSize: set.MaxPerOwner,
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

// dateOf is a day as the store reads it. The day is heldDay's, which
// formatted it as a date, so it parses.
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

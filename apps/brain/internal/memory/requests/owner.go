package requests

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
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
	ids := owner.IDs()
	rows, err := r.ListOwnerActiveMemories(ctx, db.ListOwnerActiveMemoriesParams{
		TeamID: team, Scope: string(owner.Scope), AgentID: ids.Agent, SessionID: ids.Session, UserID: ids.User, PersonID: ids.Person,
		Today: dateOf(day), PageSize: set.MaxPerOwner,
	})
	if err != nil {
		return nil, fmt.Errorf("reading the owner's memories: %w", err)
	}
	return rows, nil
}

// waitingOn is the new memories proposed for an owner, waiting for approval,
// that would hold on day, newest first. A person's own memory, and what is
// known of someone in a chat, are kept, never proposed, so none waits for one.
func waitingOn(ctx context.Context, r ownerLists, team uuid.UUID, owner memory.Owner, set db.GetMemorySortSettingsRow, day string) ([]db.ListOwnerWaitingMemoriesRow, error) {
	if keepsUnasked(owner.Scope) {
		return nil, nil
	}
	ids := owner.IDs()
	rows, err := r.ListOwnerWaitingMemories(ctx, db.ListOwnerWaitingMemoriesParams{
		TeamID: team, Scope: string(owner.Scope), AgentID: ids.Agent, SessionID: ids.Session,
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

// keepsUnasked is whether a scope's memories are kept with no approval.
func keepsUnasked(s memory.Scope) bool { return s == memory.User || s == memory.About }

// aboutReads reads whom a request is about, and what a member may do; the
// store does, and a transaction.
type aboutReads interface {
	memory.Members
	GetAboutPerson(ctx context.Context, arg db.GetAboutPersonParams) (db.GetAboutPersonRow, error)
}

// personOf is whom a request is about; found is false once they are gone.
func personOf(ctx context.Context, r aboutReads, req db.MemoryRequest) (p db.GetAboutPersonRow, found bool, err error) {
	p, err = r.GetAboutPerson(ctx, db.GetAboutPersonParams{ID: *req.PersonID, TeamID: req.TeamID})
	if errors.Is(err, pgx.ErrNoRows) {
		return p, false, nil
	}
	if err != nil {
		return p, false, fmt.Errorf("reading who the request is about: %w", err)
	}
	return p, true, nil
}

// maySay is whether by may say what a request holds of p: as memory.MaySay
// has it, or of themselves when it was asked, whoever their account is let in
// as since.
func maySay(ctx context.Context, r memory.Members, req db.MemoryRequest, by uuid.UUID, p db.GetAboutPersonRow) (bool, error) {
	if ofSelf(req, by) {
		return true, nil
	}
	return memory.MaySay(ctx, r, req.TeamID, by, p.UserID)
}

// ofSelf is whether by was, when it was asked, whom a request is about.
func ofSelf(req db.MemoryRequest, by uuid.UUID) bool {
	return req.PersonUserID != nil && *req.PersonUserID == by
}

// mayAsk is why what the person asked for may not be kept, or "": their own
// memory by someone who may not keep one, or what someone else does by one who
// may speak only of themselves.
func mayAsk(ctx context.Context, r aboutReads, req db.MemoryRequest) (string, error) {
	if !keepsUnasked(memory.Scope(req.Scope)) {
		return "", nil
	}
	if req.UserID == nil {
		return "the person who said it is gone", nil
	}
	if memory.Scope(req.Scope) == memory.User {
		if may, err := mayKeep(ctx, r, req.TeamID, *req.UserID); err != nil || may {
			return "", err
		}
		return memory.MayNotKeep, nil
	}
	p, found, err := personOf(ctx, r, req)
	if err != nil {
		return "", err
	}
	if !found {
		return personGone, nil
	}
	if may, err := maySay(ctx, r, req, *req.UserID, p); err != nil || may {
		return "", err
	}
	return memory.OnlyOfThemselves, nil
}

const personGone = "the person it is about is gone"

// mayKeep is whether the person who asked may keep a memory of their own,
// as they may write one by hand: a guest, or someone who has left, may not.
func mayKeep(ctx context.Context, r memory.Members, team, user uuid.UUID) (bool, error) {
	may, err := r.MemberMay(ctx, db.MemberMayParams{TeamID: team, UserID: user, Action: memory.WriteAction})
	if err != nil {
		return false, fmt.Errorf("checking the person may keep a memory: %w", err)
	}
	return may, nil
}

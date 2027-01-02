package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// MayReadAll is whether the caller may read every conversation in the
// team. The store asks it in the transaction, only when the answer decides
// something: a move that would carry someone's own conversations.
type MayReadAll func(ctx context.Context) (bool, error)

// MayGrant is whether the caller may let someone speak with role. The store
// asks it in the transaction, of the role a sender's own user keeps.
type MayGrant func(ctx context.Context, role string) (bool, error)

// The lock order, stated here only; elsewhere a comment points here. Every
// path that takes more than one of these locks takes the channel, its team,
// then the users before any row that names them (memberships, senders,
// conversations, messages, runs, requests, schedules, watchers). Each path
// that waits on a bind, or a bind on it, with what it takes:
//
//   - a bind, an unbind (BindSender, UnbindSender): the channel and its team
//     shared (shareChannel), the users locked in id order (lockUsers), then
//     the binding and the rows carried;
//   - a channel's delete (DeleteChannel): its WhatsApp number's accounts,
//     which the delete cascades to, then the channel, then its users, as a
//     bot's add or change takes the number then the channel
//     (store.holdNumberAndChannel), so neither waits on the other in turn;
//   - a member's removal (RemoveMember): a channel user, then their
//     membership, devices, memory requests, memories and senders, then the
//     user when nothing names them. Those rows go in that order, not the
//     list's, which is safe as each is reached only through the user, locked
//     first; a device is claimed holding the membership (ClaimDevice), so a
//     removal finds every device linked before it;
//   - a memory write, by a person or an agent: the team, the user, then the
//     membership (memory.ownerIn, memory.HoldOwner);
//   - a memory request's finish: the team, its person, their membership,
//     then the request (requests.holdAskersMembership), held again for
//     whoever a bind moved it to;
//   - a role change: the team, the rename (the user), then the role
//     (UpdateMember);
//   - a delivered message: the channel, the team and the sender's user, then
//     its conversation (gateway.holdForDelivery);
//   - anything that takes a run's conversation and then writes the run: its
//     finish, a delegate's too, cancel, park, a steer taken, a question
//     expired, a wait for a room ended, a parent's delegates reaped (they
//     name the parent's user): the run's user first (holds.RunUser,
//     holds.UserOf);
//   - an agent's hand-over: a post deciding its hand-overs holds the run's
//     user, then the conversation (gateway.DecideHandovers); a delivery holds
//     the tagging run's user and the handed agent's run at work's, in id
//     order, then the conversation, looking again under a savepoint when
//     another run began meanwhile (holds.RunsUsers,
//     gateway.holdDeliveryPeople); a chain's stop holds its stopper, then
//     the conversation, and cancels its runs after, each as a cancel does
//     (StopChainRuns);
//   - an answer to a request: the answerer and the run's user, in id order,
//     as a bind locks two users, then the conversation (holds.RunUserAnd);
//   - a fire, or a take-over, already holding its schedule's or watcher's
//     row: only tries for the user, and lets go when a bind holds them
//     (triggers.gateOf, triggers.holdTaker).
//
// A run started from the dashboard (StartRun) takes its conversation, then
// names its caller, without holding them first: the caller signs in, so no
// bind deletes them or carries rows from them, and the conversation is a
// dashboard one, which no bind rewrites. CarryUser rewrites a user's
// conversations and runs in one statement whose order among tables is not
// promised, so each path above is tested with the bind taking the run, or
// the messages, first. DECISIONS.md says which pairs are tested, and how.
//
// The other writers of a column CarryUser rewrites take no user lock
// either: a rating (GiveRunFeedback), an improvement decided, reverted or
// cleared (proposals.Decider), a blueprint proposal applied
// (MarkProposalApplied) and an MCP connection made (UpsertOAuthConnection).
// None of them can meet a bind. A bind carries only from a channel user
// (carry), and these are written only through the API, by a person who
// signs in, which a channel user never does: they have no session. A
// question answered (answerQuestion) and a request given up (Supersede)
// from chat are written in the delivery's transaction, which has locked
// the sender's user already (gateway.holdForDelivery), and so is the schedule
// or watcher that a yes confirms (triggers.TakeMessage).
//
// A way to rate, decide or connect from chat would change that, and must
// lock the user before any row that names them, as holdForDelivery does. A
// rating would deadlock without it: a person rating a run, while a bind
// brings their channel user's rating of the same run, writes the same
// (run_id, user_id) key. The rating's foreign-key check on the user waits
// on the bind's user lock, and the bind's unique check on that key waits
// on the rating's insert.

// BindSender is ApproveSender. When it moved the last binding of a channel
// user, their history goes to the new user, and they are deleted, or kept
// out of the team when anything still names them (carryAndDrop). Their own
// conversations and memories move only when mayReadAll says yes, else
// ErrPrivateHistory. A new user deleted while this was decided is ErrGone.
func (s *Store) BindSender(ctx context.Context, arg db.ApproveSenderParams, mayReadAll MayReadAll) (db.ApproveSenderRow, error) {
	var row db.ApproveSenderRow
	err := s.InTx(ctx, func(q *db.Queries) error {
		if err := shareChannel(ctx, q, arg.ChannelID); err != nil {
			return err
		}
		if err := lockUsers(ctx, q, arg.ExpectedHolder, &arg.UserID); err != nil {
			return err
		}
		var err error
		if row, err = q.ApproveSender(ctx, arg); err != nil {
			return err
		}
		if from, ok := lost(row.Linked > 0, arg.ExpectedHolder, arg.UserID); ok {
			return carryAndDrop(ctx, q, from, arg.UserID, mayReadAll)
		}
		return nil
	})
	return row, err
}

// BindSenderAsNew is ApproveSenderAsNew, settled as BindSender is. The
// sender's own channel user, found again while still in the team, keeps
// their role, so mayGrant must say yes to it, else ErrRoleNotCovered; it is
// read and locked in the transaction, so it is the role kept. The holder
// spoke through this sender last, so their history goes to whoever speaks
// through it now, and no caller's reach is asked.
func (s *Store) BindSenderAsNew(ctx context.Context, arg db.ApproveSenderAsNewParams, mayGrant MayGrant) (db.ApproveSenderAsNewRow, error) {
	var row db.ApproveSenderAsNewRow
	err := s.InTx(ctx, func(q *db.Queries) error {
		if err := shareChannel(ctx, q, arg.ChannelID); err != nil {
			return err
		}
		ids := []uuid.UUID{}
		if arg.ExpectedHolder != nil {
			ids = append(ids, *arg.ExpectedHolder)
		}
		if err := q.LockUsersAndChannelUser(ctx, db.LockUsersAndChannelUserParams{
			Ids: ids, Subject: arg.ChannelID.String() + ":" + arg.SenderRef,
		}); err != nil {
			return fmt.Errorf("locking the users the approval settles: %w", err)
		}
		kept, err := q.FindChannelUserRole(ctx, db.FindChannelUserRoleParams{ChannelID: arg.ChannelID, SenderRef: arg.SenderRef})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			// No user of the sender's own yet: the approval makes one, with
			// the role given, so there is no kept role to cover.
		case err != nil:
			return fmt.Errorf("reading the sender's own user's role: %w", err)
		case kept != arg.Role:
			ok, err := mayGrant(ctx, kept)
			if err != nil {
				return err
			}
			if !ok {
				return ErrRoleNotCovered
			}
		}
		if row, err = q.ApproveSenderAsNew(ctx, arg); err != nil {
			return err
		}
		if from, ok := lost(row.Linked > 0, arg.ExpectedHolder, row.UserID); ok {
			return carryAndDrop(ctx, q, from, row.UserID, alwaysMayRead)
		}
		return nil
	})
	return row, err
}

// UnbindSender is RemoveSender, with the user who lost their last binding
// deleted, or kept out of the team when anything still names them
// (dropLost).
func (s *Store) UnbindSender(ctx context.Context, arg db.RemoveSenderParams) (bool, error) {
	var removed bool
	err := s.InTx(ctx, func(q *db.Queries) error {
		if err := shareChannel(ctx, q, arg.ChannelID); err != nil {
			return err
		}
		if err := lockUsers(ctx, q, arg.ExpectedHolder, nil); err != nil {
			return err
		}
		var err error
		if removed, err = q.RemoveSender(ctx, arg); err != nil {
			return err
		}
		if removed && arg.ExpectedHolder != nil {
			return dropLost(ctx, q, *arg.ExpectedHolder)
		}
		return nil
	})
	return removed, err
}

// DeleteChannel deletes a channel, and its senders with it, then settles
// each channel user it leaves speaking as nobody as a removed sender's is.
// Its number and then the channel are locked first (the order above), so
// no sender is bound to it between reading its users and its delete: a bind
// shares the channel before anything else.
func (s *Store) DeleteChannel(ctx context.Context, id uuid.UUID) error {
	return s.InTx(ctx, func(q *db.Queries) error {
		if err := q.LockWhatsAppNumber(ctx, id); err != nil {
			return fmt.Errorf("locking the channel's number: %w", err)
		}
		if err := q.LockChannel(ctx, id); err != nil {
			return fmt.Errorf("locking the channel: %w", err)
		}
		users, err := q.ListChannelUsersOf(ctx, id)
		if err != nil {
			return fmt.Errorf("reading the channel's users: %w", err)
		}
		if len(users) > 0 {
			if _, err := q.LockUsers(ctx, users); err != nil {
				return fmt.Errorf("locking the channel's users: %w", err)
			}
		}
		if err := q.DeleteChannel(ctx, id); err != nil {
			return err
		}
		for _, u := range users {
			if err := dropLost(ctx, q, u); err != nil {
				return err
			}
		}
		return nil
	})
}

// RemoveMember takes a user out of a team with what the team's agents
// remember about them, and signs out the devices they linked to it, for
// good: let back in, they link again. What goes on with words said on those
// is stopped once they are out; db.ErrStopPartWay is that not all of it could
// be asked to. A channel user, who exists for that team alone, loses their
// senders there and is deleted, unless anything names them.
func (s *Store) RemoveMember(ctx context.Context, teamID, userID uuid.UUID) error {
	var devices []uuid.UUID
	err := s.InTx(ctx, func(q *db.Queries) error {
		// A channel user is locked first, as every path locks users before
		// memberships, so the delete reads a message sent meanwhile. A user
		// who logs in is never deleted, and is not held up.
		if err := q.LockChannelUser(ctx, userID); err != nil {
			return fmt.Errorf("locking the user: %w", err)
		}
		if err := q.RemoveTeamMember(ctx, db.RemoveTeamMemberParams{TeamID: teamID, UserID: userID}); err != nil {
			return err
		}
		var err error
		if devices, err = q.SignOutMemberDevices(ctx, db.SignOutMemberDevicesParams{TeamID: teamID, UserID: userID}); err != nil {
			return fmt.Errorf("signing their devices out: %w", err)
		}
		// The membership, then the requests, then the memories: the order a
		// request being finished holds them in.
		if err := q.ForgetUserMemoryRequests(ctx, db.ForgetUserMemoryRequestsParams{TeamID: teamID, UserID: &userID}); err != nil {
			return fmt.Errorf("forgetting what they asked the team to remember: %w", err)
		}
		if _, err := q.ForgetUserMemories(ctx, db.ForgetUserMemoriesParams{TeamID: teamID, UserID: &userID}); err != nil {
			return fmt.Errorf("forgetting what the team remembers about them: %w", err)
		}
		if err := q.UnbindTeamSenders(ctx, db.UnbindTeamSendersParams{TeamID: teamID, UserID: userID}); err != nil {
			return fmt.Errorf("taking their senders: %w", err)
		}
		if _, err := q.DeleteLostChannelUser(ctx, userID); err != nil {
			return fmt.Errorf("deleting the channel user: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	var failed []error
	for _, d := range devices {
		failed = append(failed, s.StopSignedOutDevice(ctx, d))
	}
	return errors.Join(failed...)
}

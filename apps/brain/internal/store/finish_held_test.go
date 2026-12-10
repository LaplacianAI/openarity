package store

import (
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// A run that finishes with a message left over starts a follow-up naming its
// user. A bind holding that user, which then carries the user's conversation,
// is waited for before the session is taken: the finish holds nothing the bind
// wants, so neither is broken off as a deadlock, and the follow-up names the
// user the run was carried to.
func TestAFinishWaitsForABindHoldingItsUser(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name      string
		dashboard bool // carryOn rather than answerChannel
		deleteOld bool // the bind deletes the user it carried from
	}{
		{name: "channel"},
		{name: "channel-deleted", deleteOld: true},
		{name: "dashboard", dashboard: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := queryStore(t)
			c := newConversation(t, s, "finish-held-"+tc.name)
			to := insertUser(t, s, "dev", "finish-held-to-"+tc.name)
			var r db.Run
			var err error
			if tc.dashboard {
				r, err = s.CreateRun(t.Context(), db.CreateRunParams{
					ID: uuid.New(), TeamID: c.team, SessionID: c.session.ID, UserID: &c.user,
					AgentID: insertAgent(t, s, c.team, "triage"), Input: "audit the exports",
				})
			} else {
				r, err = c.startRun(t, s.Queries, nil, "hello")
			}
			if err != nil {
				t.Fatalf("starting the run: %v", err)
			}
			running(t, s, r.ID)
			if err := s.AddSteer(t.Context(), db.AddSteerParams{RunID: r.ID, Text: "one more thing"}); err != nil {
				t.Fatalf("AddSteer: %v", err)
			}

			bind, err := s.pool.Begin(t.Context())
			if err != nil {
				t.Fatalf("Begin: %v", err)
			}
			defer func() { _ = bind.Rollback(t.Context()) }()
			bq := db.New(bind)
			if _, err := bq.LockUsers(t.Context(), []uuid.UUID{c.user, to}); err != nil {
				t.Fatalf("LockUsers: %v", err)
			}

			type result struct {
				followUp uuid.UUID
				err      error
			}
			finished := make(chan result, 1)
			go func() {
				out := "Done."
				_, followUp, err := s.FinishRunWithEvent(t.Context(),
					db.FinishRunParams{ID: r.ID, Worker: "w-1", Status: "succeeded", Output: &out},
					db.AppendRunEventParams{RunID: r.ID, Kind: "finished", Payload: []byte(`{"status":"succeeded"}`), Worker: "w-1"})
				finished <- result{followUp, err}
			}()
			waitBlockedBy(t, s, bind)

			if err := bq.CarryUser(t.Context(), db.CarryUserParams{FromUser: c.user, ToUser: to}); err != nil {
				t.Fatalf("the bind carrying the conversation: %v", err)
			}
			if tc.deleteOld {
				if _, err := bind.Exec(t.Context(), `DELETE FROM users WHERE id = $1`, c.user); err != nil {
					t.Fatalf("the bind deleting the user: %v", err)
				}
			}
			if err := bind.Commit(t.Context()); err != nil {
				t.Fatalf("the bind: %v", err)
			}

			got := <-finished
			if got.err != nil {
				t.Fatalf("FinishRunWithEvent: %v", got.err)
			}
			if got.followUp == uuid.Nil {
				t.Fatal("the leftover message started no follow-up")
			}
			next, err := s.GetRun(t.Context(), got.followUp)
			if err != nil {
				t.Fatalf("GetRun: %v", err)
			}
			if next.UserID == nil || *next.UserID != to {
				t.Errorf("the follow-up names user %v, want %s, whom the bind carried the run to", next.UserID, to)
			}
		})
	}
}

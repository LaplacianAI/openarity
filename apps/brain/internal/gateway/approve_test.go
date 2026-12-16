package gateway

import (
	"crypto/sha256"
	"encoding/json"
	"maps"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/approval"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

func TestOnlyAWholeYesOrNoIsATypedAnswer(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		text, trigger string
		want          Decision
		code          string
		ok            bool
	}{
		{text: "yes", want: Approve, ok: true},
		{text: "Y", want: Approve, ok: true},
		{text: "no.", want: Decline, ok: true},
		{text: "n", want: Decline, ok: true},
		{text: "yes 7k2f", want: Approve, code: "7K2F", ok: true},
		{text: "  No   9ABC! ", want: Decline, code: "9ABC", ok: true},
		{text: "@openarity yes 7K2F", want: Approve, code: "7K2F", ok: true},
		{text: "<@U0BOT> yes", want: Approve, ok: true},
		{text: "oa, yes 7K2F", trigger: "oa", want: Approve, code: "7K2F", ok: true},
		{text: "sure, yes 7K2F"},
		{text: "yes please"},
		{text: "yes 7K2"},
		{text: "yes 7KO0"},
		{text: "no 1234"},
		{text: "yes 7K2é"},
		{text: "yes 7K2F now"},
		{text: "yeah"},
		{text: "oa", trigger: "oa"},
		{text: ""},
	} {
		d, code, ok := typed(c.text, c.trigger)
		if ok != c.ok || d != c.want || code != c.code {
			t.Errorf("typed(%q, %q) = %q %q %v, want %q %q %v", c.text, c.trigger, d, code, ok, c.want, c.code, c.ok)
		}
	}
}

func TestAPollVoteIsMatchedByTheHashOfItsOption(t *testing.T) {
	t.Parallel()

	approve := sha256.Sum256([]byte("Approve 7K2F"))
	decline := sha256.Sum256([]byte("Decline 7K2F"))
	other := sha256.Sum256([]byte("Approve 9ABC"))

	if d, ok := pollChoice("7K2F", [][]byte{approve[:]}); !ok || d != Approve {
		t.Errorf("a vote to approve = %q %v", d, ok)
	}
	if d, ok := pollChoice("7K2F", [][]byte{decline[:]}); !ok || d != Decline {
		t.Errorf("a vote to decline = %q %v", d, ok)
	}
	if _, ok := pollChoice("7K2F", [][]byte{other[:]}); ok {
		t.Error("a vote on another request's poll matched this one")
	}
	if _, ok := pollChoice("7K2F", nil); ok {
		t.Error("an empty vote matched")
	}
}

// A tap on one request of a prompt that asks for several settles that one:
// its notice says where every request of the prompt stands, read after the
// decision, so the ones still waiting are redrawn with their buttons. A tap
// on the next says both; a tap on one over already says the same.
func TestATapSaysWhereEachRequestOfItsPromptStands(t *testing.T) {
	t.Parallel()

	team, run, person := uuid.New(), uuid.New(), uuid.New()
	ch := Channel{ID: uuid.New(), TeamID: team, AgentID: anAgent()}
	request := func(tool, code string) db.Approval {
		return db.Approval{
			ID: uuid.New(), TeamID: team, RootRunID: run, Tool: tool, Code: code, Status: "pending",
			RequestedFor: &person, ExpiresAt: time.Now().Add(time.Hour),
		}
	}
	restart, clear := request("restart_service", "K7AA"), request("clear_cache", "M3BB")
	prompt, err := json.Marshal(approval.Prompt{Said: "May I?", Requests: []approval.PromptRequest{
		{ID: restart.ID.String(), Code: restart.Code, Tool: restart.Tool, Ask: true},
		{ID: clear.ID.String(), Code: clear.Code, Tool: clear.Tool, Ask: true},
	}})
	if err != nil {
		t.Fatal(err)
	}
	f := &inboxStore{
		requests: map[uuid.UUID]db.Approval{restart.ID: restart, clear.ID: clear},
		prompts:  map[db.GetApprovalPromptParams]db.GetApprovalPromptRow{},
	}
	for _, a := range []db.Approval{restart, clear} {
		key := db.GetApprovalPromptParams{ChannelID: ch.ID, PostedRef: "C1:1.000001", RunID: run, ApprovalID: a.ID.String()}
		f.prompts[key] = db.GetApprovalPromptRow{Text: "May I?", Detail: prompt}
	}
	tapping := func(a db.Approval) chat {
		return chat{q: f, ch: ch, m: Delivery{UserID: person, Inbound: Inbound{Answer: &Answer{
			ApprovalID: a.ID.String(), Decision: Approve, Message: "C1:1.000001", Handle: json.RawMessage(`{"h":1}`),
		}}}}
	}
	standing := func() map[string]string {
		t.Helper()
		var n ReplyNotice
		if err := json.Unmarshal(f.notices[len(f.notices)-1].Detail, &n); err != nil {
			t.Fatal(err)
		}
		if !n.Settled || n.Original == nil {
			t.Fatalf("notice %+v: want a settling one with its prompt", n)
		}
		return n.Standing
	}

	if _, err := tapping(restart).decide(t.Context(), restart, Approve, ""); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{restart.ID.String(): "Approved: restart_service."}
	if got := standing(); !maps.Equal(got, want) {
		t.Errorf("first tap: standing %v, want %v (clear_cache still waiting)", got, want)
	}

	if _, err := tapping(clear).decide(t.Context(), f.requests[clear.ID], Decline, ""); err != nil {
		t.Fatal(err)
	}
	want[clear.ID.String()] = "Declined: clear_cache."
	if got := standing(); !maps.Equal(got, want) {
		t.Errorf("second tap: standing %v, want %v", got, want)
	}

	over := f.requests[restart.ID]
	if _, err := answerTap(t.Context(), tapping(restart), tap{over: &over}); err != nil {
		t.Fatal(err)
	}
	if got := standing(); !maps.Equal(got, want) {
		t.Errorf("a tap on one over: standing %v, want %v", got, want)
	}

	// With none of its requests over, where they stand is not known rather
	// than an empty map, which a stored notice would read back as nil.
	f.requests[restart.ID], f.requests[clear.ID] = restart, clear
	if got, err := tapping(clear).standing(t.Context(), &Settled{Detail: prompt}); err != nil || got != nil {
		t.Errorf("none over: %v, %v; want nil", got, err)
	}

	// Typed, it names no message: there is no prompt to redraw, so nothing
	// is read of where its requests stand.
	typed := tapping(clear)
	typed.m.Answer = nil
	if got, err := typed.standing(t.Context(), nil); err != nil || got != nil {
		t.Errorf("no prompt: %v, %v; want nothing", got, err)
	}
	if got, err := typed.standing(t.Context(), &Settled{Detail: []byte(`{"requests":7}`)}); err != nil || got != nil {
		t.Errorf("a prompt that does not read: %v, %v; want nothing", got, err)
	}
}

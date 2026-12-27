package improve

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// conversation is a run's reads with messages around it: before and after
// its end, nothing else.
type conversation struct {
	before []db.ListMessagesBeforeRow
	after  []db.ListMessagesAfterRow
}

func (c conversation) GetRun(_ context.Context, id uuid.UUID) (db.Run, error) {
	return db.Run{ID: id, Status: "succeeded"}, nil
}

func (c conversation) GetRunFinishedSeq(context.Context, uuid.UUID) (*int64, error) {
	seq := int64(10)
	return &seq, nil
}

func (c conversation) ListMessagesBefore(context.Context, db.ListMessagesBeforeParams) ([]db.ListMessagesBeforeRow, error) {
	return c.before, nil
}

func (c conversation) ListMessagesAfter(context.Context, db.ListMessagesAfterParams) ([]db.ListMessagesAfterRow, error) {
	return c.after, nil
}

func (c conversation) ListTreeRuns(context.Context, uuid.UUID) ([]db.ListTreeRunsRow, error) {
	return nil, nil
}

func (c conversation) ListTreeApprovals(context.Context, uuid.UUID) ([]db.ListTreeApprovalsRow, error) {
	return nil, nil
}

func (c conversation) ListRunEvents(context.Context, db.ListRunEventsParams) ([]db.RunEvent, error) {
	return nil, nil
}

func (c conversation) SessionHasOutsider(context.Context, db.SessionHasOutsiderParams) (bool, error) {
	return false, nil
}

func (c conversation) HandoverAgentNames(context.Context, uuid.UUID) ([]db.HandoverAgentNamesRow, error) {
	return []db.HandoverAgentNamesRow{{Name: "Scout"}, {Name: "Ledger"}}, nil
}

// The conversation a judge or a digest reads shows who a message mentions,
// as the message keeps them, and never a phone number: not one a mention
// names, and not one kept in a form that does not read.
func TestEvidenceShowsMentionsByNameNotNumber(t *testing.T) {
	t.Parallel()

	named := []byte(`[{"token":"@919876543210","name":"Dheekshitha","handle":"@180204043514073"}]`)
	ev, err := gather(t.Context(), conversation{
		before: []db.ListMessagesBeforeRow{{SenderName: "asha", Text: "ask @919876543210 about the walk", Mentions: named}},
		after:  []db.ListMessagesAfterRow{{SenderName: "asha", Text: "and @919800000000?", Mentions: []byte("not json")}},
	}, uuid.New(), false)
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	read := strings.Join(ev.context, "\n") + "\n" + strings.Join(ev.next, "\n")
	if !strings.Contains(read, "Dheekshitha (@180204043514073)") || !strings.Contains(read, "and someone?") {
		t.Errorf("the evidence reads %q; want the mention by name, and the unreadable one as someone", read)
	}
	if strings.Contains(read, "919876543210") || strings.Contains(read, "919800000000") {
		t.Errorf("the evidence reads %q; want no phone number", read)
	}
}

// A person whose name reads as an agent's of the team or as "you" is marked one
// to the judge, as to every agent; one with no name is a person.
func TestTheJudgeTellsAPersonFromAnAgent(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{"asha": "asha", "you": "you (a person)", "x (agent)": "x (agent) (a person)", "": "person", " \u200b": "person", "scout": "scout (person)", "Scouts": "Scouts"} {
		if got := speaker(name, []string{"Ledger", "Scout"}); got != want {
			t.Errorf("speaker(%q) = %q, want %q", name, got, want)
		}
	}
	ev, err := gather(t.Context(), conversation{
		before: []db.ListMessagesBeforeRow{{SenderName: "ledger", Text: "one"}},
		after:  []db.ListMessagesAfterRow{{SenderName: "SCOUT", Text: "two"}},
	}, uuid.New(), false)
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	if got := strings.Join(append(ev.context, ev.next...), "|"); got != "ledger (person): one|SCOUT (person): two" {
		t.Errorf("the judge reads %q", got)
	}
}

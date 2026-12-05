package proposals

import (
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/harness"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

func fact(text string) *MemoryState { return &MemoryState{Scope: "team", Text: text} }

func held(text string) *MemoryState {
	id := uuid.New()
	return &MemoryState{ID: &id, Scope: "team", Text: text}
}

// Each memory kind has one shape, and a memory is held to its owner's
// columns and to the text rules a person's memory meets.
func TestAMemoryProposalIsHeldToItsShape(t *testing.T) {
	agent, session := uuid.New(), uuid.New()
	old := held("Prod runs on GCP.")
	moved := *old
	moved.ID, moved.Text = nil, "Prod runs on GKE."
	otherOwner := moved
	otherOwner.Scope, otherOwner.AgentID = "agent", &agent
	same := *old
	same.ID = nil
	badDate := "Friday"
	custom := AgentState{Agent: harness.Request{Kind: harness.KindCustom, Instructions: "Answer."}}
	edit := AgentState{Agent: harness.Request{Kind: harness.KindCustom, Instructions: "Answer, then close."}}
	if err := Check(KindInstructions, Snapshot{Agent: &custom}, Snapshot{Agent: &edit}); err != nil {
		t.Fatalf("the agent change alone: %v", err)
	}

	ok := []struct {
		name   string
		kind   Kind
		b, a   *MemoryState
		extras func(*Snapshot, *Snapshot)
	}{
		{"new", KindMemoryNew, nil, fact("Prod runs on GKE."), nil},
		{"edit", KindMemoryEdit, old, &moved, nil},
		{"drop", KindMemoryDrop, old, nil, nil},
		{"an agent's", KindMemoryNew, nil, &MemoryState{Scope: "agent", AgentID: &agent, Text: "Refunds go through Stripe."}, nil},
		{"a conversation's", KindMemoryNew, nil, &MemoryState{Scope: "conversation", SessionID: &session, Text: "This is release 3.2."}, nil},
	}
	for _, c := range ok {
		if err := Check(c.kind, Snapshot{Memory: c.b}, Snapshot{Memory: c.a}); err != nil {
			t.Errorf("%s: %v, want it allowed", c.name, err)
		}
	}

	refused := []struct {
		name string
		kind Kind
		b, a Snapshot
	}{
		{"new replacing one", KindMemoryNew, Snapshot{Memory: old}, Snapshot{Memory: fact("x")}},
		{"new with an id", KindMemoryNew, Snapshot{}, Snapshot{Memory: held("x")}},
		{"edit naming nothing", KindMemoryEdit, Snapshot{Memory: fact("x")}, Snapshot{Memory: fact("y")}},
		{"edit to another owner", KindMemoryEdit, Snapshot{Memory: old}, Snapshot{Memory: &otherOwner}},
		{"edit changing nothing", KindMemoryEdit, Snapshot{Memory: old}, Snapshot{Memory: &same}},
		{"drop making one", KindMemoryDrop, Snapshot{Memory: old}, Snapshot{Memory: fact("x")}},
		{"a person's own", KindMemoryNew, Snapshot{}, Snapshot{Memory: &MemoryState{Scope: "user", Text: "I work in IST."}}},
		{"an agent's with no agent", KindMemoryNew, Snapshot{}, Snapshot{Memory: &MemoryState{Scope: "agent", Text: "x"}}},
		{"the team's naming a conversation", KindMemoryNew, Snapshot{}, Snapshot{Memory: &MemoryState{Scope: "team", SessionID: &session, Text: "x"}}},
		{"a conversation's naming an agent", KindMemoryNew, Snapshot{}, Snapshot{Memory: &MemoryState{Scope: "conversation", SessionID: &session, AgentID: &agent, Text: "x"}}},
		{"empty", KindMemoryNew, Snapshot{}, Snapshot{Memory: fact("  ")}},
		{"an invisible character", KindMemoryNew, Snapshot{}, Snapshot{Memory: fact("Prod\u200b runs on GKE.")}},
		{"space around it", KindMemoryNew, Snapshot{}, Snapshot{Memory: fact(" Prod runs on GKE.")}},
		{"a date that is not one", KindMemoryNew, Snapshot{}, Snapshot{Memory: &MemoryState{Scope: "team", Text: "x", ValidUntil: &badDate}}},
		{"an agent beside it", KindMemoryNew, Snapshot{}, Snapshot{Memory: fact("x"), Agent: &AgentState{}}},
		{"a memory on an agent kind", KindInstructions, Snapshot{Agent: &custom}, Snapshot{Agent: &edit, Memory: fact("x")}},
	}
	for _, c := range refused {
		if err := Check(c.kind, c.b, c.a); !Refused(err) {
			t.Errorf("%s: err = %v, want refused", c.name, err)
		}
	}
}

// The change a person reads is the fact as text, and always and the date as
// values, each only when it differs.
func TestAMemoryChangeIsTheFact(t *testing.T) {
	old := held("Prod runs on GCP.")
	old.Always = true
	moved := *old
	moved.ID, moved.Text = nil, "Prod runs on GKE."

	edit := Changes(Proposal{Row: row(KindMemoryEdit), Before: Snapshot{Memory: old}, After: Snapshot{Memory: &moved}}, Names{})
	if len(edit) != 1 || edit[0].Field != "text" || edit[0].Before != "Prod runs on GCP." || edit[0].After != "Prod runs on GKE." {
		t.Errorf("edit = %+v, want only the text", edit)
	}
	drop := Changes(Proposal{Row: row(KindMemoryDrop), Before: Snapshot{Memory: old}}, Names{})
	if len(drop) != 2 || drop[0].After != nil || drop[1].Field != "always" || drop[1].After != "off" {
		t.Errorf("drop = %+v, want the text gone and always off", drop)
	}

	if m := Marks(KindMemoryNew, Snapshot{}, Snapshot{Memory: fact("found by search")}); len(m) != 0 {
		t.Errorf("marks of a memory found by search = %v, want none", m)
	}
	if m := Marks(KindMemoryDrop, Snapshot{Memory: old}, Snapshot{}); len(m) != 1 || m[0] != MarkChangesBehaviour {
		t.Errorf("marks of dropping a memory in every prompt = %v, want changes_behaviour", m)
	}
}

func row(k Kind) db.ImprovementProposal { return db.ImprovementProposal{Kind: string(k)} }

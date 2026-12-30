package agent

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// twiceAsking makes one request of each kind, with a block of its own after
// the system prompt, as the plan and reflection patterns do.
type twiceAsking struct{}

func (twiceAsking) Name() PatternName { return PatternCustom }

func (twiceAsking) Run(ctx context.Context, in Input) (Result, error) {
	req := Request{System: append(slices.Clone(in.Spec.System), Content{Type: ContentText, Text: "pattern"})}
	if _, err := in.Model.Complete(ctx, req); err != nil {
		return Result{}, err
	}
	if _, err := in.Model.Stream(ctx, req); err != nil {
		return Result{}, err
	}
	return Result{Output: "done", Messages: in.Messages}, nil
}

func tailRun(t *testing.T, spec Spec) []Request {
	t.Helper()
	model := &recordingClient{}
	r, err := New(func(Endpoint) (ModelClient, error) { return model, nil }, twiceAsking{})
	if err != nil {
		t.Fatalf("New() = %v", err)
	}
	spec.Pattern = PatternCustom
	if _, err := r.Run(t.Context(), spec, nil, Endpoint{}, nil); err != nil {
		t.Fatalf("Run() = %v", err)
	}
	return model.requests()
}

// firstWords is the first word of each system block, enough to tell them apart.
func firstWords(blocks []Content) []string {
	var out []string
	for _, b := range blocks {
		first, _, _ := strings.Cut(b.Text, " ")
		out = append(out, strings.TrimSpace(first))
	}
	return out
}

func TestTheTailComesAfterEveryOtherSystemBlock(t *testing.T) {
	spec := Spec{
		System: System("instructions"),
		Skills: []Skill{{Name: "review", Description: "reviews"}},
		Tail:   []Content{{Type: ContentText, Text: "memories"}},
	}
	plain := spec
	plain.Tail = nil

	before, after := tailRun(t, plain), tailRun(t, spec)
	if len(after) != 2 || len(before) != 2 {
		t.Fatalf("requests = %d and %d, want 2 each", len(before), len(after))
	}
	for i, req := range after {
		want := append(firstWords(before[i].System), "memories")
		if got := firstWords(req.System); !slices.Equal(got, want) {
			t.Errorf("request %d system = %q, want %q", i, got, want)
		}
		// instructions, the skills listing and the pattern's own block
		if len(req.System) != 4 {
			t.Errorf("request %d has %d system blocks, want 4", i, len(req.System))
		}
		if req.System[len(req.System)-1].Cacheable {
			t.Errorf("request %d: the tail was marked cacheable", i)
		}
	}
}

func TestTheParsersRequestCarriesNoTail(t *testing.T) {
	got := tailRun(t, Spec{
		Tail:         []Content{{Type: ContentText, Text: "memories"}},
		OutputSchema: &OutputSchema{Name: "answer", JSON: []byte(`{"type":"object"}`)},
		Parser:       true,
	})
	if len(got) != 3 {
		t.Fatalf("requests = %d, want the pattern's 2 and the parser's", len(got))
	}
	if slices.Contains(firstWords(got[2].System), "memories") {
		t.Errorf("the parser's system = %q, want no tail", firstWords(got[2].System))
	}
}

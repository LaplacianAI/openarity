package runtime

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// A reply, a question, a file sent and a block shown are posts, each in the
// words people read; an event of any other kind, or one with no words, is
// not.
func TestWhatAnAgentSaysIsAPost(t *testing.T) {
	surf, err := surface.Parse(json.RawMessage(`{"components":[{"id":"root","component":"Text","text":"Pick a region"}]}`), nil)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	msg, err := surf.Message("call-1")
	if err != nil {
		t.Fatalf("Message: %v", err)
	}
	cases := []struct {
		name    string
		payload any
		kind    string
		text    string
		isAPost bool
	}{
		{"a reply", stream.Said{Text: "on it"}, "said", "on it", true},
		{"a question", stream.Asked{Question: "which region?"}, "asked", "which region?", true},
		{"a file", stream.FileSent{Caption: "the chart", File: stream.File{Filename: "chart.png"}}, "file", "Sent chart.png: the chart", true},
		{"a block", stream.UI{Spec: msg}, "show", "Pick a region", true},
		{"a reply of nothing", stream.Said{Text: "  "}, "", "", false},
		{"a block that is no block", stream.UI{Spec: json.RawMessage(`{}`)}, "", "", false},
		{"a step", stepPayload{Step: 1}, "", "", false},
	}
	for _, c := range cases {
		kind, text, ok := postOf(c.payload)
		if ok != c.isAPost || kind != c.kind || text != c.text {
			t.Errorf("%s: postOf = %q, %q, %v; want %q, %q, %v", c.name, kind, text, ok, c.kind, c.text, c.isAPost)
		}
	}
	long := strings.Repeat("é", maxEventText)
	if _, text, _ := postOf(stream.Said{Text: long}); len(text) > maxEventText {
		t.Errorf("a post of %d bytes; want it cut to %d", len(text), maxEventText)
	}
}

// postWriter records which write an event took.
type postWriter struct {
	failing
	posts []string
	plain []string
}

func (w *postWriter) AppendRunEvent(_ context.Context, arg db.AppendRunEventParams) (int32, error) {
	w.plain = append(w.plain, arg.Kind)
	return 1, nil
}

func (w *postWriter) AppendPostEvent(_ context.Context, arg db.AppendRunEventParams, kind, text string) (int32, error) {
	w.posts = append(w.posts, arg.Kind+">"+kind+":"+text)
	return 1, nil
}

// An event that is a post is written with its post; any other is written as
// it always was.
func TestAPostEventIsWrittenWithItsPost(t *testing.T) {
	w := &postWriter{}
	run := uuid.New()
	if _, err := appendEventSeq(t.Context(), w, run, "w1", "said", stream.Said{Text: "on it"}); err != nil {
		t.Fatal(err)
	}
	if _, err := appendEventSeq(t.Context(), w, run, "w1", "step", stepPayload{Step: 2}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(w.posts, "|") != "said>said:on it" || strings.Join(w.plain, "|") != "step" {
		t.Errorf("posts %q, plain %q; want the reply with its post and the step alone", w.posts, w.plain)
	}
}

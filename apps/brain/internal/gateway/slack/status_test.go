package slack_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/slack"
)

func editor(t *testing.T) gateway.StatusEditor {
	t.Helper()
	e, ok := slack.New().(gateway.StatusEditor)
	if !ok {
		t.Fatal("slack is not a StatusEditor")
	}
	return e
}

var aStatus = &gateway.Status{Lines: []gateway.StatusLine{
	{Text: "Using `Bash`…", Step: true},
	{Text: "I'll look at the disk."},
	{Text: "Using `read_logs`…", Step: true},
	{By: "researcher", Text: "Old images take 40 GB."},
}}

func statusOut(st *gateway.Status) gateway.Outbound {
	return gateway.Outbound{ID: "run:4", Session: gateway.Session{Ref: thread}, Kind: "event", Text: "Using `read_logs`…", Status: st}
}

// A status is posted as its words, a delegate's under its name, then its
// steps on one small line with no code marks: a message, landing where a
// later line edits it.
func TestAStatusIsPostedAsBlocks(t *testing.T) {
	reqs, err := replier(t).Reply(gateway.Channel{}, statusOut(aStatus), creds(), receivedAt)
	if err != nil || len(reqs) != 1 {
		t.Fatalf("Reply = %d, %v", len(reqs), err)
	}
	if !reqs[0].StatusDrawn {
		t.Error("a status drawn whole does not say so")
	}
	if !strings.HasSuffix(reqs[0].URL, "/chat.postMessage") || reqs[0].Posted == nil {
		t.Errorf("%s, Posted %v; want a post that reads where it landed", reqs[0].URL, reqs[0].Posted != nil)
	}
	text, bs, _ := sentBlocks(t, reqs[0].Body)
	if got := types(bs); got != "markdown,context,markdown,context" {
		t.Fatalf("blocks %s", got)
	}
	if bs[0]["text"] != "I'll look at the disk." || bs[2]["text"] != "Old images take 40 GB." {
		t.Errorf("words %v, %v", bs[0]["text"], bs[2]["text"])
	}
	by, _ := bs[1]["elements"].([]any)
	steps, _ := bs[3]["elements"].([]any)
	if len(by) != 1 || plainOf(by[0]) != "researcher" || len(steps) != 1 || plainOf(steps[0]) != "Using Bash… · Using read_logs…" {
		t.Errorf("by %v, steps %v", bs[1]["elements"], bs[3]["elements"])
	}
	if text != "Old images take 40 GB." {
		t.Errorf("notification %q, want the newest words", text)
	}
}

// A status past what one message holds is posted as the row's own line.
func TestAStatusTooLongIsPostedAsItsLine(t *testing.T) {
	var lines []gateway.StatusLine
	for range 60 {
		lines = append(lines, gateway.StatusLine{Text: "words"})
	}
	reqs, err := replier(t).Reply(gateway.Channel{}, statusOut(&gateway.Status{Lines: lines}), creds(), receivedAt)
	if err != nil || len(reqs) != 1 {
		t.Fatalf("Reply = %d, %v", len(reqs), err)
	}
	var b struct {
		Markdown string `json:"markdown_text"`
	}
	if err := json.Unmarshal(reqs[0].Body, &b); err != nil || b.Markdown != "Using `read_logs`…" {
		t.Errorf("sent %s, want the row's own line", reqs[0].Body)
	}
	if reqs[0].StatusDrawn {
		t.Error("the row's own line says it drew the whole status")
	}
}

// An edit draws the whole status into the message at ref with chat.update.
func TestAStatusIsEditedInPlace(t *testing.T) {
	req, err := editor(t).EditStatus(gateway.Channel{}, gateway.OpenMessage{Ref: "C2147483705:1763544800.000700"}, statusOut(aStatus), creds(), receivedAt)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(req.URL, "/chat.update") || req.Header.Get("Authorization") != "Bearer "+token {
		t.Errorf("%s %v", req.URL, req.Header)
	}
	var b struct {
		Channel, TS string
		Blocks      []slackBlock
	}
	if err := json.Unmarshal(req.Body, &b); err != nil {
		t.Fatal(err)
	}
	if b.Channel != "C2147483705" || b.TS != "1763544800.000700" || types(b.Blocks) != "markdown,context,markdown,context" {
		t.Errorf("edit %s", req.Body)
	}
}

// A message chat.update will never edit is ErrNotEditable; anything else it
// says is read as a post's answer is.
func TestAnEditsRefusalsAreRead(t *testing.T) {
	req, err := editor(t).EditStatus(gateway.Channel{}, gateway.OpenMessage{Ref: "C2147483705:1763544800.000700"}, statusOut(aStatus), creds(), receivedAt)
	if err != nil {
		t.Fatal(err)
	}
	for answer, want := range map[string]error{
		`{"ok":true}`: nil,
		`{"ok":false,"error":"message_not_found"}`:   gateway.ErrNotEditable,
		`{"ok":false,"error":"cant_update_message"}`: gateway.ErrNotEditable,
		`{"ok":false,"error":"edit_window_closed"}`:  gateway.ErrNotEditable,
		`{"ok":false,"error":"invalid_auth"}`:        gateway.ErrUnsendable,
		`{"ok":false,"error":"ratelimited"}`:         errors.New("retried"),
	} {
		got := req.Accepted(200, []byte(answer))
		switch {
		case want == nil && got != nil, want != nil && got == nil:
			t.Errorf("%s: %v, want %v", answer, got, want)
		case errors.Is(want, gateway.ErrNotEditable) != errors.Is(got, gateway.ErrNotEditable),
			errors.Is(want, gateway.ErrUnsendable) != errors.Is(got, gateway.ErrUnsendable):
			t.Errorf("%s: %v, want %v", answer, got, want)
		}
	}
}

// A ref that names no message, or a status past one message, is not edited.
func TestAStatusEditIsRefusedBeforeItIsSent(t *testing.T) {
	if _, err := editor(t).EditStatus(gateway.Channel{}, gateway.OpenMessage{Ref: "nowhere"}, statusOut(aStatus), creds(), receivedAt); err == nil {
		t.Error("an edit of nowhere was built")
	}
	var lines []gateway.StatusLine
	for range 60 {
		lines = append(lines, gateway.StatusLine{Text: "words"})
	}
	_, err := editor(t).EditStatus(gateway.Channel{}, gateway.OpenMessage{Ref: "C2147483705:1763544800.000700"}, statusOut(&gateway.Status{Lines: lines}), creds(), receivedAt)
	if !errors.Is(err, gateway.ErrStatusFull) {
		t.Errorf("a status of 60 words: %v, want ErrStatusFull", err)
	}
}

package telegram_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/telegram"
)

var aStatus = &gateway.Status{Lines: []gateway.StatusLine{
	{Text: "Using `Bash`…", Step: true},
	{Text: "I'll look at the disk."},
	{Text: "Using `read_logs`…", Step: true},
	{By: "re_searcher", Text: "Old images take 40 GB."},
}}

const wantStatus = "I'll look at the disk.\n\n_re\\_searcher_\n\nOld images take 40 GB.\n\n_Using `Bash`… · Using `read_logs`…_"

func statusOut(st *gateway.Status) gateway.Outbound {
	out := outbound("4242", "Using `read_logs`…")
	out.Kind, out.InReplyTo, out.Status = "event", "", st
	return out
}

func editor(t *testing.T) gateway.StatusEditor {
	t.Helper()
	e, ok := telegram.New().(gateway.StatusEditor)
	if !ok {
		t.Fatal("telegram is not a StatusEditor")
	}
	return e
}

// A status is posted as one rich message: its words, a delegate's under its
// name in italics, then its steps on one italic line. It reads where it
// landed, as an incoming message's id is written.
func TestAStatusIsPostedAsOneRichMessage(t *testing.T) {
	t.Parallel()

	reqs, bodies := reply(t, statusOut(aStatus))
	if len(reqs) != 1 || bodies[0].RichMessage.Markdown != wantStatus {
		t.Fatalf("sent %+v, want %q", bodies, wantStatus)
	}
	if reqs[0].Posted == nil {
		t.Fatal("a post that does not read where it landed")
	}
	if !reqs[0].StatusDrawn {
		t.Error("a status drawn whole does not say so")
	}
	for answer, want := range map[string]string{
		`{"ok":true,"result":{"message_id":17,"chat":{"id":-1004242}}}`: "-1004242:17",
		`{"ok":false}`: "",
		`{"ok":false,"result":{"message_id":17,"chat":{"id":-1004242}}}`: "",
		`{"ok":true,"result":{}}`: "",
		`not json`:                "",
	} {
		if got := reqs[0].Posted([]byte(answer)); got != want {
			t.Errorf("Posted(%s) = %q, want %q", answer, got, want)
		}
	}
}

// A status past one message is posted as the row's own line.
func TestAStatusTooLongIsPostedAsItsLine(t *testing.T) {
	t.Parallel()

	reqs, bodies := reply(t, statusOut(&gateway.Status{Lines: []gateway.StatusLine{{Text: strings.Repeat("words ", 6000)}}}))
	if len(bodies) != 1 || bodies[0].RichMessage.Markdown != "Using `read_logs`…" {
		t.Errorf("sent %d parts, first %q; want the row's own line", len(bodies), bodies[0].RichMessage.Markdown)
	}
	if reqs[0].StatusDrawn {
		t.Error("the row's own line says it drew the whole status")
	}
}

// An edit draws the whole status into the message at ref.
func TestAStatusIsEditedInPlace(t *testing.T) {
	t.Parallel()

	req, err := editor(t).EditStatus(gateway.Channel{}, gateway.OpenMessage{Ref: "4242:17"}, statusOut(aStatus), creds(), receivedAt)
	if err != nil {
		t.Fatal(err)
	}
	if req.URL != "https://api.telegram.org/bot"+token+"/editMessageText" {
		t.Errorf("URL %s", req.URL)
	}
	var b struct {
		ChatID      int64                     `json:"chat_id"`
		MessageID   int64                     `json:"message_id"`
		RichMessage struct{ Markdown string } `json:"rich_message"`
	}
	if err := json.Unmarshal(req.Body, &b); err != nil {
		t.Fatal(err)
	}
	if b.ChatID != 4242 || b.MessageID != 17 || b.RichMessage.Markdown != wantStatus {
		t.Errorf("edit %s", req.Body)
	}
}

// Telegram says why it refused an edit in a 400's body: a message gone or
// past editing is ErrNotEditable, one already showing these words is done,
// and anything else is the request failing.
func TestAnEditsRefusalsAreRead(t *testing.T) {
	t.Parallel()

	req, err := editor(t).EditStatus(gateway.Channel{}, gateway.OpenMessage{Ref: "4242:17"}, statusOut(aStatus), creds(), receivedAt)
	if err != nil || req.Refused == nil {
		t.Fatalf("%v, Refused set %v", err, req.Refused != nil)
	}
	for answer, want := range map[string]string{
		`{"ok":false,"description":"Bad Request: message is not modified: specified new message content is the same"}`: "done",
		`{"ok":false,"description":"Bad Request: message to edit not found"}`:                                          "not editable",
		`{"ok":false,"description":"Bad Request: message can't be edited"}`:                                            "not editable",
		`{"ok":false,"description":"Too Many Requests: retry after 5"}`:                                                "failed",
		`not json`: "failed",
	} {
		got := req.Refused(400, []byte(answer))
		var was string
		switch {
		case got == nil:
			was = "done"
		case errors.Is(got, gateway.ErrNotEditable):
			was = "not editable"
		default:
			was = "failed"
		}
		if was != want {
			t.Errorf("%s: %s (%v), want %s", answer, was, got, want)
		}
	}
}

// A ref that names no message in a chat, or a status past one message, is
// not edited.
func TestAStatusEditIsRefusedBeforeItIsSent(t *testing.T) {
	t.Parallel()

	for _, ref := range []string{"4242", "x:17", "4242:x", ""} {
		if _, err := editor(t).EditStatus(gateway.Channel{}, gateway.OpenMessage{Ref: ref}, statusOut(aStatus), creds(), receivedAt); err == nil {
			t.Errorf("an edit of %q was built", ref)
		}
	}
	long := &gateway.Status{Lines: []gateway.StatusLine{{Text: strings.Repeat("words ", 6000)}}}
	if _, err := editor(t).EditStatus(gateway.Channel{}, gateway.OpenMessage{Ref: "4242:17"}, statusOut(long), creds(), receivedAt); !errors.Is(err, gateway.ErrStatusFull) {
		t.Errorf("a status past one message: %v, want ErrStatusFull", err)
	}
}

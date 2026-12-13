package whatsapp

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

var (
	posting = time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)

	aStatus = &gateway.Status{Lines: []gateway.StatusLine{
		{Text: "I'll look at the disk."},
		{Text: "Using `Bash`…", Step: true},
		{By: "researcher", Text: "found **it**"},
		{Text: "Using `read_logs`…", Step: true},
	}}
)

const drawnStatus = "I'll look at the disk.\n\n_researcher_\n\nfound *it*\n\n_Using `Bash`… · Using `read_logs`…_"

func statusOut(st *gateway.Status) gateway.Outbound {
	out := answer("Using `read_logs`…")
	out.Kind, out.InReplyTo, out.ID, out.Status = "event", "", "run-1:4", st
	return out
}

func editor(t *testing.T) gateway.StatusEditor {
	t.Helper()
	e, ok := New().(gateway.StatusEditor)
	if !ok {
		t.Fatal("whatsapp edits no status")
	}
	return e
}

// A run's first status line posts the status whole, as one message, the
// provider saying it drew it and reading where it landed.
func TestAStatusIsPostedWholeAsOneMessage(t *testing.T) {
	reqs, err := replier(t).Reply(gateway.Channel{}, statusOut(aStatus), nil, posting)
	if err != nil || len(reqs) != 1 {
		t.Fatalf("Reply = %d requests, %v; want one", len(reqs), err)
	}
	if !reqs[0].StatusDrawn || reqs[0].Posted == nil || reqs[0].Posted([]byte("3EB0AA")) != "3EB0AA" {
		t.Errorf("drawn %v, posted %v; want drawn, reading the id it landed as", reqs[0].StatusDrawn, reqs[0].Posted != nil)
	}
	p, err := ReadPart(reqs[0])
	if want := (Part{ID: "run-1:4:0", To: "919876543210@s.whatsapp.net", Text: drawnStatus}); err != nil || !reflect.DeepEqual(p, want) {
		t.Errorf("part = %+v, %v\nwant %+v", p, err, want)
	}
}

// A status past one message is sent as the row's own line, not drawn.
func TestAStatusPastOneMessageIsTheRowsLine(t *testing.T) {
	long := &gateway.Status{Lines: []gateway.StatusLine{{Text: strings.Repeat("words ", partRunes/5)}}}
	reqs, err := replier(t).Reply(gateway.Channel{}, statusOut(long), nil, posting)
	if err != nil || len(reqs) != 1 || reqs[0].StatusDrawn {
		t.Fatalf("Reply = %+v, %v; want the row's line alone, not drawn", reqs, err)
	}
	if p, _ := ReadPart(reqs[0]); p.Text != "Using `read_logs`…" {
		t.Errorf("text %q; want the row's own line", p.Text)
	}
	if reqs[0].Posted == nil {
		t.Error("the line does not read where it landed, so the next line cannot edit it")
	}
}

// An edit draws every line into the open message, as an edit of it.
func TestAStatusEditRedrawsTheOpenMessage(t *testing.T) {
	req, err := editor(t).EditStatus(gateway.Channel{}, gateway.OpenMessage{Ref: "3EB0AA", At: posting}, statusOut(aStatus), nil, posting.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	p, err := ReadPart(req)
	if want := (Part{ID: editID("run-1:4", drawnStatus), To: "919876543210@s.whatsapp.net", Text: drawnStatus, Edit: "3EB0AA"}); err != nil || !reflect.DeepEqual(p, want) {
		t.Errorf("part = %+v, %v\nwant %+v", p, err, want)
	}
	if !strings.HasPrefix(p.ID, "run-1:4:edit:") {
		t.Errorf("id %q; want the row's id, then :edit:", p.ID)
	}
}

// A row's edit drawing the same words is the same part, so a retry never
// sends it twice; one drawing a line queued since is another part, so it is
// sent and the line shown.
func TestAnEditsIDFollowsItsWords(t *testing.T) {
	open := gateway.OpenMessage{Ref: "3EB0AA", At: posting}
	idOf := func(st *gateway.Status) string {
		t.Helper()
		req, err := editor(t).EditStatus(gateway.Channel{}, open, statusOut(st), nil, posting.Add(time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		p, err := ReadPart(req)
		if err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	more := &gateway.Status{Lines: append(slices.Clone(aStatus.Lines), gateway.StatusLine{Text: "Using `df`…", Step: true})}
	if a, b := idOf(aStatus), idOf(aStatus); a != b {
		t.Errorf("the same words: %q, then %q; want one id", a, b)
	}
	if a, b := idOf(aStatus), idOf(more); a == b {
		t.Errorf("a line more is still %q; want a new id", a)
	}
}

// WhatsApp takes an edit for 15 minutes: a message posted 14 or more ago
// is not edited, so the sender posts a new one.
func TestAStatusIsEditedForFourteenMinutes(t *testing.T) {
	for _, tc := range []struct {
		after time.Duration
		want  error
	}{
		{after: editFor - time.Second},
		{after: editFor, want: gateway.ErrNotEditable},
		{after: time.Hour, want: gateway.ErrNotEditable},
		// Posted after now makes no sense: not edited rather than trusted.
		{after: -time.Second, want: gateway.ErrNotEditable},
	} {
		_, err := editor(t).EditStatus(gateway.Channel{}, gateway.OpenMessage{Ref: "3EB0AA", At: posting}, statusOut(aStatus), nil, posting.Add(tc.after))
		if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
			t.Errorf("%v after: %v, want %v", tc.after, err, tc.want)
		}
	}
	if editFor >= 15*time.Minute {
		t.Errorf("edits for %v; WhatsApp takes them for 15 minutes", editFor)
	}
	// A message whose post time was never known is not edited.
	if _, err := editor(t).EditStatus(gateway.Channel{}, gateway.OpenMessage{Ref: "3EB0AA"}, statusOut(aStatus), nil, posting); !errors.Is(err, gateway.ErrNotEditable) {
		t.Errorf("no post time: %v, want ErrNotEditable", err)
	}
}

// A status grown past one message is full; one with nothing to name, or
// no status, is refused.
func TestAStatusEditThatCannotBeMade(t *testing.T) {
	open := gateway.OpenMessage{Ref: "3EB0AA", At: posting}
	long := &gateway.Status{Lines: []gateway.StatusLine{{Text: strings.Repeat("words ", partRunes/5)}}}
	if _, err := editor(t).EditStatus(gateway.Channel{}, open, statusOut(long), nil, posting); !errors.Is(err, gateway.ErrStatusFull) {
		t.Errorf("a long status: %v, want ErrStatusFull", err)
	}
	for name, tc := range map[string]struct {
		open gateway.OpenMessage
		out  gateway.Outbound
	}{
		"no message":      {open: gateway.OpenMessage{At: posting}, out: statusOut(aStatus)},
		"no status":       {open: open, out: statusOut(nil)},
		"no conversation": {open: open, out: gateway.Outbound{ID: "r", Status: aStatus}},
	} {
		_, err := editor(t).EditStatus(gateway.Channel{}, tc.open, tc.out, nil, posting)
		if err == nil || errors.Is(err, gateway.ErrNotEditable) || errors.Is(err, gateway.ErrStatusFull) {
			t.Errorf("%s: %v, want refused", name, err)
		}
	}
}

// An edit is text alone: one quoting a message, or with no words, is not a
// part.
func TestAnEditIsTextAlone(t *testing.T) {
	for name, p := range map[string]Part{
		"quoting":  {ID: "r", To: "x@s.whatsapp.net", Text: "hi", Quote: "3EB0C767", Edit: "3EB0AA"},
		"a poll":   {ID: "r", To: "x@s.whatsapp.net", Poll: &Poll{Question: "q", Options: []string{"a", "b"}}, Edit: "3EB0AA"},
		"no words": {ID: "r", To: "x@s.whatsapp.net", Edit: "3EB0AA"},
	} {
		req, err := request(p)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ReadPart(req); err == nil {
			t.Errorf("%s: read back as a part", name)
		}
	}
}

// Landed hands the request's answer the id, as an HTTP answer's body, and
// is nothing for a request that reads no answer.
func TestLandedTellsTheRequestItsID(t *testing.T) {
	var got string
	req := gateway.OutboundRequest{Accepted: func(status int, body []byte) error {
		got = string(body)
		return nil
	}}
	if err := Landed(req, "3EB0AA"); err != nil || got != "3EB0AA" {
		t.Errorf("Landed = %v, told %q; want 3EB0AA", err, got)
	}
	if err := Landed(gateway.OutboundRequest{}, "3EB0AA"); err != nil {
		t.Errorf("Landed with no reader = %v", err)
	}
}

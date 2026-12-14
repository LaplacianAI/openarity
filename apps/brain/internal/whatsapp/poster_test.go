package whatsapp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	gwa "github.com/LaplacianAI/openarity/apps/brain/internal/gateway/whatsapp"
	"github.com/LaplacianAI/openarity/apps/brain/internal/mention"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

func part(t *testing.T, p gwa.Part) gateway.OutboundRequest {
	t.Helper()
	reqs, err := gwa.New().(gateway.Replier).Reply(gateway.Channel{}, gateway.Outbound{ //nolint:errcheck // it is a Replier
		ID: "run-1", Session: gateway.Session{Ref: p.To, Kind: gateway.SessionDirect}, InReplyTo: p.Quote, Kind: "answer", Text: p.Text,
	}, nil, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	return reqs[0]
}

// filePart is a file reply's part, built by the adapter as the outbox does,
// its stream reading data as the outbox's reads the store.
func filePart(t *testing.T, to string, f *gateway.OutFile, data []byte) gateway.OutboundRequest {
	t.Helper()
	if f.Size == 0 {
		f.Size = int64(len(data))
	}
	reqs, err := gwa.New().(gateway.Replier).Reply(gateway.Channel{}, gateway.Outbound{ //nolint:errcheck // it is a Replier
		ID: "run-1", Session: gateway.Session{Ref: to, Kind: gateway.SessionDirect}, Kind: "file", Text: f.Name, File: f,
	}, nil, time.Time{})
	if err != nil || len(reqs) != 1 {
		t.Fatalf("Reply = %d requests, %v", len(reqs), err)
	}
	req := reqs[0]
	req.Stream.Open = func(context.Context) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil }
	return req
}

func TestAPartIsTypedThenSentAndRecorded(t *testing.T) {
	f, ch, cli := connected(t)
	if err := f.a.Post(t.Context(), ch, part(t, gwa.Part{To: priya.String(), Text: "It waited on the lock."})); err != nil {
		t.Fatalf("Post: %v", err)
	}
	if len(cli.sent) != 1 || cli.sent[0].to.String() != priya.String() || cli.sent[0].msg.GetExtendedTextMessage().GetText() != "It waited on the lock." {
		t.Fatalf("sent %+v", cli.sent)
	}
	if len(cli.presences) != 2 || cli.presences[0] != "composing" || cli.presences[1] != "paused" {
		t.Errorf("presences %v; want typing, then stopped", cli.presences)
	}
	if want := typing("It waited on the lock.", 0); !containsDuration(f.slept, want) {
		t.Errorf("waited %v; want the typing time %v among them", f.slept, want)
	}
	if _, ok := f.store.sent[ch.String()+"/run-1:0"]; !ok {
		t.Error("the part was not recorded as sent")
	}
}

// A retry after a lost answer finds the part sent and sends nothing.
func TestAPartSentBeforeIsNotSentAgain(t *testing.T) {
	f, ch, cli := connected(t)
	req := part(t, gwa.Part{To: priya.String(), Text: "once"})
	for range 2 {
		if err := f.a.Post(t.Context(), ch, req); err != nil {
			t.Fatalf("Post: %v", err)
		}
	}
	if len(cli.sent) != 1 {
		t.Fatalf("sent %d times; want once", len(cli.sent))
	}
}

func TestTwoPartsToOneChatAreSpacedApart(t *testing.T) {
	f, ch, _ := connected(t)
	for _, text := range []string{"one", "two"} {
		req := part(t, gwa.Part{To: priya.String(), Text: text})
		req.Body = []byte(strings.Replace(string(req.Body), "run-1:0", "run-1:"+text, 1))
		if err := f.a.Post(t.Context(), ch, req); err != nil {
			t.Fatal(err)
		}
	}
	// The fake clock moves only by what was waited, so the second send
	// waits whatever the first one's typing left of the gap.
	var total time.Duration
	for _, d := range f.slept {
		total += d
	}
	if total < chatGap+typing("two", 0) {
		t.Fatalf("waited %v in all; want at least the %v gap and the typing", total, chatGap)
	}
}

func TestAPartThatCannotBeSentIsGivenUp(t *testing.T) {
	f, ch, _ := connected(t)
	for name, req := range map[string]gateway.OutboundRequest{
		"not a part":     {URL: "https://example.com", Body: []byte(`{}`)},
		"no such person": {URL: gwa.SendURL, Body: []byte(`{"id":"r:0","to":"@@@","text":"hi"}`)},
	} {
		if err := f.a.Post(t.Context(), ch, req); !errors.Is(err, gateway.ErrUnsendable) {
			t.Errorf("%s: Post = %v; want it unsendable", name, err)
		}
	}
}

func TestAPartThatCannotGoYetIsRetried(t *testing.T) {
	f, ch, cli := connected(t)
	req := part(t, gwa.Part{To: priya.String(), Text: "hi"})
	if err := f.a.Post(t.Context(), uuid.New(), req); err == nil || errors.Is(err, gateway.ErrUnsendable) {
		t.Errorf("a channel not held = %v; want a retry", err)
	}
	cli.Disconnect()
	if err := f.a.Post(t.Context(), ch, req); err == nil || errors.Is(err, gateway.ErrUnsendable) {
		t.Errorf("not connected = %v; want a retry", err)
	}
	if len(cli.sent) != 0 {
		t.Error("something was sent")
	}
}

// An answer quotes the message it answers when the connection still has it,
// and quotes nothing rather than an empty box when it does not.
func TestAnAnswerQuotesTheMessageItRemembers(t *testing.T) {
	f, ch, cli := connected(t)
	cli.emit(incoming("Q1", &waE2E.Message{Conversation: proto.String("why did it fail?")}))
	eventually(t, "the message taken", func() bool { return len(f.receiver.delivered()) == 1 })

	if err := f.a.Post(t.Context(), ch, part(t, gwa.Part{To: priya.String(), Text: "the lock", Quote: "Q1"})); err != nil {
		t.Fatal(err)
	}
	ci := cli.sent[0].msg.GetExtendedTextMessage().GetContextInfo()
	if ci.GetStanzaID() != "Q1" || ci.GetParticipant() != priya.String() || ci.GetQuotedMessage().GetConversation() != "why did it fail?" {
		t.Fatalf("quote %+v; want Q1, its sender and its words", ci)
	}

	req := part(t, gwa.Part{To: priya.String(), Text: "and", Quote: "FORGOTTEN"})
	req.Body = []byte(strings.Replace(string(req.Body), "run-1:0", "run-1:9", 1))
	if err := f.a.Post(t.Context(), ch, req); err != nil {
		t.Fatal(err)
	}
	if cli.sent[1].msg.GetExtendedTextMessage().GetContextInfo() != nil {
		t.Error("a message the connection does not remember was quoted")
	}
}

func containsDuration(ds []time.Duration, want time.Duration) bool {
	for _, d := range ds {
		if d == want {
			return true
		}
	}
	return false
}

var _ = db.LeaseWhatsAppAccountsRow{}

func TestAPollPartIsSentAsASingleChoicePoll(t *testing.T) {
	f, ch, cli := connected(t)
	options := gateway.PollOptions("7K2F")
	body := `{"id":"run-1:1","to":"` + priya.String() + `","poll":{"question":"Allow create_issue on github? (7K2F)","options":["` + options[0] + `","` + options[1] + `"]}}`
	if err := f.a.Post(t.Context(), ch, gateway.OutboundRequest{URL: gwa.SendURL, Body: []byte(body)}); err != nil {
		t.Fatalf("Post: %v", err)
	}
	if len(cli.sent) != 1 {
		t.Fatalf("sent %+v", cli.sent)
	}
	poll := cli.sent[0].msg.GetPollCreationMessage()
	if poll == nil || poll.GetName() != "Allow create_issue on github? (7K2F)" || poll.GetSelectableOptionsCount() != 1 {
		t.Fatalf("sent %+v; want a single-choice poll", cli.sent[0].msg)
	}
	var got []string
	for _, o := range poll.GetOptions() {
		got = append(got, o.GetOptionName())
	}
	if len(got) != 2 || got[0] != options[0] || got[1] != options[1] {
		t.Errorf("options %q; want %q verbatim, as the vote is matched by their hash", got, options)
	}
	if len(cli.sent[0].msg.GetMessageContextInfo().GetMessageSecret()) != 32 {
		t.Error("the poll carries no message secret, so a vote on it could not be decrypted")
	}
	if _, ok := f.store.sent[ch.String()+"/run-1:1"]; !ok {
		t.Error("the poll was not recorded as sent")
	}
}

// A vote on a surface's poll is a choice on that surface, found by the
// poll's message; a vote on an approval's poll is still an answer by hash.
// Only a poll's part is kept to be found that way.
func TestAVoteOnASurfacesPollIsAChoiceOnIt(t *testing.T) {
	f, ch, cli := connected(t)
	post := func(id string) string {
		t.Helper()
		body := `{"id":"` + id + `","to":"` + priya.String() + `","poll":{"question":"Pause Digest?","options":["Yes","No"]}}`
		if err := f.a.Post(t.Context(), ch, gateway.OutboundRequest{URL: gwa.SendURL, Body: []byte(body)}); err != nil {
			t.Fatalf("Post: %v", err)
		}
		return f.store.snapshot().sent[ch.String()+"/"+id]
	}
	surfacePoll, approvalPoll := post("run-1:7"+gwa.PollPart), post("run-1:1")
	text := `{"id":"run-1:8:0","to":"` + priya.String() + `","text":"hi"}`
	if err := f.a.Post(t.Context(), ch, gateway.OutboundRequest{URL: gwa.SendURL, Body: []byte(text)}); err != nil {
		t.Fatalf("Post: %v", err)
	}
	if polls := f.store.snapshot().polls; len(polls) != 2 {
		t.Errorf("kept as polls: %v; want the two polls alone", polls)
	}

	no := sha256.Sum256([]byte("No"))
	cli.votes = map[types.MessageID][][]byte{"V1": {no[:]}, "V2": {no[:]}}
	on := func(id types.MessageID, poll string) *events.Message {
		return incoming(id, &waE2E.Message{PollUpdateMessage: &waE2E.PollUpdateMessage{
			PollCreationMessageKey: &waCommon.MessageKey{ID: proto.String(poll)},
		}})
	}
	cli.votes["V3"], cli.votes["V4"] = [][]byte{no[:]}, [][]byte{no[:]}
	cli.emit(on("V1", surfacePoll))
	cli.emit(on("V2", approvalPoll))
	// A poll whose record is gone, pruned or never written, and a vote that
	// names no poll: matched by hash alone, as an approval's vote is.
	cli.emit(on("V3", "GONE"))
	cli.emit(vote("V4"))
	eventually(t, "the votes delivered", func() bool { return len(f.receiver.delivered()) == 4 })
	got := f.receiver.delivered()
	if c := got[0][0]; c.Choice == nil || c.Choice.Surface != "run-1:7" || len(c.Choice.Hashes) != 1 || c.Answer != nil {
		t.Errorf("the surface's vote = %+v %+v; want a choice on run-1:7", c.Choice, c.Answer)
	}
	for i, name := range []string{"the approval's vote", "a vote on a poll gone", "a vote naming no poll"} {
		if a := got[i+1][0]; a.Answer == nil || a.Choice != nil {
			t.Errorf("%s = %+v %+v; want an answer by hash", name, a.Choice, a.Answer)
		}
	}
}

// A vote whose poll cannot be read is dropped and said, never taken for an
// answer by hash; the message after it still arrives.
func TestAVoteWhosePollCannotBeReadIsDropped(t *testing.T) {
	f, _, cli := connected(t)
	f.store.mu.Lock()
	f.store.pollErr = errors.New("the database is down")
	f.store.mu.Unlock()
	no := sha256.Sum256([]byte("No"))
	cli.votes = map[types.MessageID][][]byte{"V1": {no[:]}}
	cli.emit(incoming("V1", &waE2E.Message{PollUpdateMessage: &waE2E.PollUpdateMessage{
		PollCreationMessageKey: &waCommon.MessageKey{ID: proto.String("P1")},
	}}))
	cli.emit(incoming("M1", &waE2E.Message{Conversation: proto.String("hi")}))

	eventually(t, "the message after it delivered", func() bool { return len(f.receiver.delivered()) == 1 })
	if in := f.receiver.delivered()[0][0]; in.Text != "hi" {
		t.Fatalf("delivered %+v; the vote went through", in)
	}
	if log := f.logText(); !strings.Contains(log, "poll could not be read") || !strings.Contains(log, "the database is down") {
		t.Errorf("log %q; want the drop and its cause", log)
	}
}

// A file is uploaded, then sent as a document naming the upload, with the
// run's name for it, its type and its caption.
func TestAFilePartIsUploadedAndSentAsADocument(t *testing.T) {
	f, ch, cli := connected(t)
	req := filePart(t, priya.String(), &gateway.OutFile{
		Name: "report.pdf", MediaType: "application/pdf", Caption: "The Q3 numbers",
	}, []byte("%PDF-1.7\n"))
	if err := f.a.Post(t.Context(), ch, req); err != nil {
		t.Fatalf("Post: %v", err)
	}
	if len(cli.uploads) != 1 || string(cli.uploads[0]) != "%PDF-1.7\n" || len(cli.sent) != 1 {
		t.Fatalf("uploaded %q, sent %+v", cli.uploads, cli.sent)
	}
	if len(cli.uploadKinds) != 1 || cli.uploadKinds[0] != whatsmeow.MediaDocument {
		t.Errorf("uploaded as %v, want a document", cli.uploadKinds)
	}
	doc := cli.sent[0].msg.GetDocumentMessage()
	if doc == nil || doc.GetFileName() != "report.pdf" || doc.GetMimetype() != "application/pdf" ||
		doc.GetCaption() != "The Q3 numbers" || doc.GetDirectPath() != "/v/t62/upload" || doc.GetFileLength() != 9 {
		t.Fatalf("sent %+v; want a document naming the upload", cli.sent[0].msg)
	}
	if _, ok := f.store.sent[ch.String()+"/run-1:0"]; !ok {
		t.Error("the document was not recorded as sent")
	}
}

// A chart's picture is uploaded as an image and sent as an image message,
// which the chat shows, with its caption; a file stays a document.
func TestAPicturePartIsUploadedAndSentAsAnImage(t *testing.T) {
	f, ch, cli := connected(t)
	req := filePart(t, priya.String(), &gateway.OutFile{
		Name: "chart.png", MediaType: "image/png", Caption: "Spend by agent", Picture: true,
	}, []byte("\x89PNG\r\n"))
	if err := f.a.Post(t.Context(), ch, req); err != nil {
		t.Fatalf("Post: %v", err)
	}
	if len(cli.uploadKinds) != 1 || cli.uploadKinds[0] != whatsmeow.MediaImage || len(cli.sent) != 1 {
		t.Fatalf("uploaded as %v, sent %+v", cli.uploadKinds, cli.sent)
	}
	msg := cli.sent[0].msg
	img := msg.GetImageMessage()
	if img == nil || msg.GetDocumentMessage() != nil || img.GetMimetype() != "image/png" ||
		img.GetCaption() != "Spend by agent" || img.GetDirectPath() != "/v/t62/upload" || img.GetFileLength() != 6 {
		t.Fatalf("sent %+v; want an image naming the upload", msg)
	}
}

// An upload that fails sends nothing, and is the outbox's to retry.
func TestAFileWhoseUploadFailsSendsNothing(t *testing.T) {
	f, ch, cli := connected(t)
	cli.uploadErr = errors.New("media server unreachable")
	req := filePart(t, priya.String(), &gateway.OutFile{Name: "a.pdf", MediaType: "application/pdf"}, []byte("x"))
	err := f.a.Post(t.Context(), ch, req)
	if err == nil || errors.Is(err, gateway.ErrUnsendable) {
		t.Fatalf("err = %v; want one the outbox retries", err)
	}
	if len(cli.sent) != 0 {
		t.Errorf("sent %+v after a failed upload", cli.sent)
	}
	if _, ok := f.store.sent[ch.String()+"/run-1:0"]; ok {
		t.Error("a part never sent was recorded as sent")
	}
}

// The upload runs under a deadline by its size, as an HTTP post does: one
// that hangs would hold up every channel this process sends for.
func TestAFileUploadHasADeadline(t *testing.T) {
	f, ch, cli := connected(t)
	req := filePart(t, priya.String(), &gateway.OutFile{Name: "a.pdf", MediaType: "application/pdf"}, []byte("x"))
	before := time.Now()
	if err := f.a.Post(t.Context(), ch, req); err != nil {
		t.Fatalf("Post: %v", err)
	}
	if cli.uploadDeadline.IsZero() {
		t.Fatal("the upload had no deadline")
	}
	if left := cli.uploadDeadline.Sub(before); left > gateway.StreamTimeout(req.Length())+time.Second {
		t.Errorf("deadline %v away, want at most %v", left, gateway.StreamTimeout(req.Length()))
	}
}

// A large file's upload is given its size's time, past a post's minute.
func TestALargeFileUploadIsGivenItsSizesTime(t *testing.T) {
	f, ch, cli := connected(t)
	req := filePart(t, priya.String(), &gateway.OutFile{Name: "a.mp4", MediaType: "video/mp4"}, []byte("x"))
	req.Stream.Size = 100 << 20
	req.Body = bytes.Replace(req.Body, []byte(`"size":1`), []byte(`"size":104857600`), 1)
	before := time.Now()
	_ = f.a.Post(t.Context(), ch, req)
	if left := cli.uploadDeadline.Sub(before); left < 5*time.Minute {
		t.Errorf("a 100 MiB upload was given %v", left)
	}
}

// A store that hands back less than the file, or a file not handed over,
// sends nothing: the first is retried, the second never can be.
func TestAFileNotWholeSendsNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		mangle func(*gateway.OutboundRequest)
		final  bool
	}{
		"short": {func(r *gateway.OutboundRequest) {
			r.Stream.Open = func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("%PDF")), nil }
		}, false},
		"not handed over": {func(r *gateway.OutboundRequest) { r.Stream.Open = nil }, true},
	} {
		t.Run(name, func(t *testing.T) {
			f, ch, cli := connected(t)
			req := filePart(t, priya.String(), &gateway.OutFile{Name: "a.pdf", MediaType: "application/pdf"}, []byte("%PDF-1.7\n"))
			tc.mangle(&req)
			err := f.a.Post(t.Context(), ch, req)
			if err == nil || errors.Is(err, gateway.ErrUnsendable) != tc.final || len(cli.sent) != 0 {
				t.Errorf("err = %v, sent %d; want it failed, final %v", err, len(cli.sent), tc.final)
			}
		})
	}
}

var (
	walkers = types.NewJID("120363025246125486", types.GroupServer)
	dLID    = types.NewJID("55293492875486", types.HiddenUserServer)
	dPN     = types.NewJID("919876500001", types.DefaultUserServer)
	kLID    = types.NewJID("180204043514073", types.HiddenUserServer)
	kPN     = types.NewJID("919876500002", types.DefaultUserServer)
)

// groupOf is a group of the two, addressed by LID, or by phone number.
func groupOf(byPhone bool) *types.GroupInfo {
	g := &types.GroupInfo{JID: walkers}
	for _, p := range [][2]types.JID{{dLID, dPN}, {kLID, kPN}} {
		send := p[0]
		if byPhone {
			send = p[1]
		}
		g.Participants = append(g.Participants, types.GroupParticipant{JID: send, LID: p[0], PhoneNumber: p[1]})
	}
	return g
}

// groupPart is a part of the n-th answer, to the group, saying text.
func groupPart(t *testing.T, n int, text string, mentions ...string) gateway.OutboundRequest {
	t.Helper()
	body, err := json.Marshal(gwa.Part{ID: fmt.Sprintf("group-%d:0", n), To: walkers.String(), Text: text, Mentions: mentions})
	if err != nil {
		t.Fatal(err)
	}
	return gateway.OutboundRequest{URL: gwa.SendURL, Body: body}
}

func sentText(cli *fakeClient, i int) (string, []string) {
	ext := cli.sent[i].msg.GetExtendedTextMessage()
	return ext.GetText(), ext.GetContextInfo().GetMentionedJID()
}

// A handle of a group's member is sent as a mention of them, at the address
// the group sends them at; one nobody in the group has stays plain text.
func TestAHandleOfAMemberIsSentAsAMention(t *testing.T) {
	for _, c := range []struct {
		name     string
		byPhone  bool
		text     string
		mentions []string
	}{
		{"a group by LID", false, "@55293492875486 @180204043514073 walk at six?", []string{dLID.String(), kLID.String()}},
		{"a group by phone", true, "@919876500001 @919876500002 walk at six?", []string{dPN.String(), kPN.String()}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, ch, cli := connected(t)
			cli.groups = map[types.JID]*types.GroupInfo{walkers: groupOf(c.byPhone)}
			if err := f.a.Post(t.Context(), ch, groupPart(t, 1, "@55293492875486 @180204043514073 walk at six?")); err != nil {
				t.Fatal(err)
			}
			text, mentions := sentText(cli, 0)
			if text != c.text || !slices.Equal(mentions, c.mentions) {
				t.Errorf("sent %q mentioning %v; want %q mentioning %v", text, mentions, c.text, c.mentions)
			}
		})
	}
	t.Run("digits nobody has", func(t *testing.T) {
		f, ch, cli := connected(t)
		cli.groups = map[types.JID]*types.GroupInfo{walkers: groupOf(false)}
		const text = "@99999999999999 and @55293492875486x are nobody"
		if err := f.a.Post(t.Context(), ch, groupPart(t, 1, text)); err != nil {
			t.Fatal(err)
		}
		if got, mentions := sentText(cli, 0); got != text || len(mentions) != 0 {
			t.Errorf("sent %q mentioning %v; want the text as is, mentioning nobody", got, mentions)
		}
	})
	t.Run("the part's own mentions kept", func(t *testing.T) {
		f, ch, cli := connected(t)
		cli.groups = map[types.JID]*types.GroupInfo{walkers: groupOf(false)}
		if err := f.a.Post(t.Context(), ch, groupPart(t, 1, "@55293492875486 you wait", dLID.String(), kLID.String())); err != nil {
			t.Fatal(err)
		}
		if _, mentions := sentText(cli, 0); !slices.Equal(mentions, []string{dLID.String(), kLID.String()}) {
			t.Errorf("mentioning %v; want the part's two, once each", mentions)
		}
	})
}

// A group whose members cannot be read still gets the part, tagging nobody
// new; a direct chat is never asked about.
func TestAPartGoesWhenNoTagCanBeMade(t *testing.T) {
	f, ch, cli := connected(t)
	cli.groupErr = errors.New("rate limited")
	if err := f.a.Post(t.Context(), ch, groupPart(t, 1, "@55293492875486 walk?")); err != nil {
		t.Fatalf("Post = %v; want the part sent", err)
	}
	if text, mentions := sentText(cli, 0); text != "@55293492875486 walk?" || len(mentions) != 0 {
		t.Errorf("sent %q mentioning %v", text, mentions)
	}

	cli.groupErr = nil
	asks := cli.groupAsks
	if err := f.a.Post(t.Context(), ch, part(t, gwa.Part{To: priya.String(), Text: "@55293492875486 walk?"})); err != nil {
		t.Fatal(err)
	}
	if len(cli.sent) != 2 || cli.groupAsks != asks {
		t.Errorf("sent %d parts, asked for a group %d more times; want the direct part sent, asking nothing", len(cli.sent), cli.groupAsks-asks)
	}
}

// A group's members are asked for once in membersFor, and again after.
func TestAGroupsMembersAreKeptForTenMinutes(t *testing.T) {
	f, ch, cli := connected(t)
	cli.groups = map[types.JID]*types.GroupInfo{walkers: groupOf(false)}
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	f.a.now = func() time.Time { return now }
	post := func(n int) {
		t.Helper()
		if err := f.a.Post(t.Context(), ch, groupPart(t, n, "@55293492875486 walk?")); err != nil {
			t.Fatal(err)
		}
	}
	post(1)
	now = now.Add(membersFor - time.Second)
	post(2)
	if cli.groupAsks != 1 {
		t.Fatalf("asked %d times within %v; want once", cli.groupAsks, membersFor)
	}
	now = now.Add(time.Second)
	post(3)
	if cli.groupAsks != 2 {
		t.Errorf("asked %d times; want again once %v passed", cli.groupAsks, membersFor)
	}
	if _, mentions := sentText(cli, 2); !slices.Equal(mentions, []string{dLID.String()}) {
		t.Errorf("the third part mentions %v", mentions)
	}
}

// A part tags at most as many as a message keeps.
func TestAPartTagsAtMostKeptMax(t *testing.T) {
	f, ch, cli := connected(t)
	g := &types.GroupInfo{JID: walkers}
	var text strings.Builder
	for i := range mention.KeptMax + 8 {
		lid := types.NewJID(fmt.Sprintf("5529349287%04d", i), types.HiddenUserServer)
		g.Participants = append(g.Participants, types.GroupParticipant{JID: lid, LID: lid})
		text.WriteString("@" + lid.User + " ")
	}
	cli.groups = map[types.JID]*types.GroupInfo{walkers: g}
	if err := f.a.Post(t.Context(), ch, groupPart(t, 1, text.String())); err != nil {
		t.Fatal(err)
	}
	if _, mentions := sentText(cli, 0); len(mentions) != mention.KeptMax {
		t.Errorf("tagged %d; want %d", len(mentions), mention.KeptMax)
	}
}

// A part sent before asks nothing of WhatsApp; one that quotes and tags
// carries both.
func TestATaggedPartIsSentOnceAndKeepsItsQuote(t *testing.T) {
	for _, byPhone := range []bool{false, true} {
		t.Run(fmt.Sprintf("by phone %v", byPhone), func(t *testing.T) { quoteAndTag(t, byPhone) })
	}
}

func quoteAndTag(t *testing.T, byPhone bool) {
	t.Helper()
	f, ch, cli := connected(t)
	cli.groups = map[types.JID]*types.GroupInfo{walkers: groupOf(byPhone)}
	want := dLID
	if byPhone {
		want = dPN
	}
	quoted := incoming("Q1", &waE2E.Message{Conversation: proto.String("who is coming?")})
	quoted.Info.Chat, quoted.Info.IsGroup = walkers, true
	cli.emit(quoted)
	eventually(t, "the message taken", func() bool { return len(f.receiver.delivered()) == 1 })

	body, err := json.Marshal(gwa.Part{ID: "group-1:0", To: walkers.String(), Text: "@55293492875486 is", Quote: "Q1"})
	if err != nil {
		t.Fatal(err)
	}
	req := gateway.OutboundRequest{URL: gwa.SendURL, Body: body}
	if err := f.a.Post(t.Context(), ch, req); err != nil {
		t.Fatal(err)
	}
	ci := cli.sent[0].msg.GetExtendedTextMessage().GetContextInfo()
	if ci.GetStanzaID() != "Q1" || ci.GetParticipant() != quoted.Info.Sender.String() ||
		ci.GetQuotedMessage().GetConversation() != "who is coming?" ||
		!slices.Equal(ci.GetMentionedJID(), []string{want.String()}) {
		t.Errorf("context %+v; want the quote whole and the tag", ci)
	}

	asks := cli.groupAsks
	if err := f.a.Post(t.Context(), ch, req); err != nil {
		t.Fatal(err)
	}
	if len(cli.sent) != 1 || cli.groupAsks != asks {
		t.Errorf("a part sent before sent again (%d) or asked (%d)", len(cli.sent), cli.groupAsks-asks)
	}
}

// The account's own handle tags nobody, by its number or its LID: a reply
// never mentions its sender.
func TestAPartNeverTagsTheAccountItself(t *testing.T) {
	pn := types.NewJID(linkedJID.User, types.DefaultUserServer)
	lid := types.NewJID("88888888888888", types.HiddenUserServer)
	for name, me := range map[string]types.JID{"by number": pn, "by LID": lid} {
		t.Run(name, func(t *testing.T) {
			f, ch, cli := connected(t)
			f.a.conn(ch).device().LID = lid
			g := groupOf(me == pn)
			g.Participants = append(g.Participants, types.GroupParticipant{JID: me, LID: lid, PhoneNumber: pn})
			cli.groups = map[types.JID]*types.GroupInfo{walkers: g}
			if err := f.a.Post(t.Context(), ch, groupPart(t, 1, "@"+me.User+" and @55293492875486")); err != nil {
				t.Fatal(err)
			}
			if _, mentions := sentText(cli, 0); len(mentions) != 1 || slices.Contains(mentions, me.String()) {
				t.Errorf("mentioning %v; want the member alone", mentions)
			}
		})
	}
}

// The account whose LID is not known yet is still no member to tag, in a
// group that sends to it by LID.
func TestAPartNeverTagsTheAccountWhoseLIDIsNotKnown(t *testing.T) {
	f, ch, cli := connected(t)
	pn := types.NewJID(linkedJID.User, types.DefaultUserServer)
	lid := types.NewJID("88888888888888", types.HiddenUserServer)
	g := groupOf(false)
	g.Participants = append(g.Participants, types.GroupParticipant{JID: lid, LID: lid, PhoneNumber: pn})
	cli.groups = map[types.JID]*types.GroupInfo{walkers: g}
	if err := f.a.Post(t.Context(), ch, groupPart(t, 1, "@88888888888888 and @55293492875486")); err != nil {
		t.Fatal(err)
	}
	if _, mentions := sentText(cli, 0); !slices.Equal(mentions, []string{dLID.String()}) {
		t.Errorf("mentioning %v; want the member alone", mentions)
	}
}

// The "you wait" notice's own mention, in a group by phone, is sent at the
// number, with its handle written as the number: one mention.
func TestANoticeInAGroupByPhoneMentionsTheNumberOnce(t *testing.T) {
	f, ch, cli := connected(t)
	cli.groups = map[types.JID]*types.GroupInfo{walkers: groupOf(true)}
	if err := f.a.Post(t.Context(), ch, groupPart(t, 1, "@55293492875486 you wait", dLID.String())); err != nil {
		t.Fatal(err)
	}
	if text, mentions := sentText(cli, 0); text != "@919876500001 you wait" || !slices.Equal(mentions, []string{dPN.String()}) {
		t.Errorf("sent %q mentioning %v", text, mentions)
	}
}

// A failed read is said once, not by each part in its wait; while the
// members read last are within their stale hour they still tag, and the
// warning says so.
func TestAFailedReadIsSaidOnce(t *testing.T) {
	f, ch, cli := connected(t)
	cli.groups = map[types.JID]*types.GroupInfo{walkers: groupOf(false)}
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	f.a.now = func() time.Time { return now }
	post := func(n int) {
		t.Helper()
		if err := f.a.Post(t.Context(), ch, groupPart(t, n, "@55293492875486 walk?")); err != nil {
			t.Fatal(err)
		}
	}
	cli.groupErr = errors.New("rate limited")
	post(1)
	post(2)
	if got := strings.Count(f.log.String(), "sent untagged"); got != 1 {
		t.Errorf("warned %d times for one failed read; want once:\n%s", got, f.log.String())
	}
	if !strings.Contains(f.log.String(), "channel_id="+ch.String()) {
		t.Errorf("the warning names no channel:\n%s", f.log.String())
	}
	if text, mentions := sentText(cli, 1); text != "@55293492875486 walk?" || len(mentions) != 0 {
		t.Errorf("in the wait, sent %q mentioning %v", text, mentions)
	}

	cli.groupErr = nil
	now = now.Add(membersFailFor)
	post(3)
	cli.groupErr = errors.New("rate limited")
	now = now.Add(membersFor + time.Minute)
	post(4)
	if _, mentions := sentText(cli, 3); !slices.Equal(mentions, []string{dLID.String()}) {
		t.Errorf("a failed read past %v mentions %v; want the members read last", membersFor, mentions)
	}
	if !strings.Contains(f.log.String(), "tagged by the members read last") {
		t.Errorf("tagging by members read last was not said:\n%s", f.log.String())
	}
	now = now.Add(time.Second)
	post(5)
	if _, mentions := sentText(cli, 4); !slices.Equal(mentions, []string{dLID.String()}) {
		t.Errorf("in the wait, the members read last tag %v", mentions)
	}
	if n := strings.Count(f.log.String(), "tagged by the members read last"); n != 1 {
		t.Errorf("said %d times for one failed read; want once", n)
	}
}

// A file to a group carries no text, so its name's handles ask nothing.
func TestAFileToAGroupAsksNothing(t *testing.T) {
	f, ch, cli := connected(t)
	cli.groups = map[types.JID]*types.GroupInfo{walkers: groupOf(false)}
	req := filePart(t, walkers.String(), &gateway.OutFile{Name: "walk @55293492875486", MediaType: "text/plain"}, []byte("six"))
	if err := f.a.Post(t.Context(), ch, req); err != nil {
		t.Fatalf("Post: %v", err)
	}
	if cli.groupAsks != 0 || len(cli.sent) != 1 {
		t.Errorf("asked %d times, sent %d; want the file sent, asking nothing", cli.groupAsks, len(cli.sent))
	}
}

// A read that hangs is cut at its own deadline, before the send's starts:
// the part goes untagged with the whole of the send's time.
func TestAHungReadLeavesTheSendItsTime(t *testing.T) {
	f, ch, cli := connected(t)
	f.a.groupReadFor = 2 * time.Second
	cli.onGroup = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	req := groupPart(t, 1, "@55293492875486 walk?")
	began := time.Now()
	if err := f.a.Post(t.Context(), ch, req); err != nil {
		t.Fatalf("Post = %v; want the part sent", err)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("Post took %v; want the read cut at its own %v", took, f.a.groupReadFor)
	}
	if text, mentions := sentText(cli, 0); text != "@55293492875486 walk?" || len(mentions) != 0 {
		t.Errorf("sent %q mentioning %v", text, mentions)
	}
	if want := req.Timeout() - time.Second; cli.sendLeft < want {
		t.Errorf("the send had %v left; want about %v, its whole deadline", cli.sendLeft, req.Timeout())
	}
}

// The account known only by its LID, in a group by LID that lists no
// number for it, is still no member to tag.
func TestAPartNeverTagsTheAccountByItsLIDAlone(t *testing.T) {
	f, ch, cli := connected(t)
	lid := types.NewJID("88888888888888", types.HiddenUserServer)
	f.a.conn(ch).device().LID = lid
	g := groupOf(false)
	g.Participants = append(g.Participants, types.GroupParticipant{JID: lid, LID: lid})
	cli.groups = map[types.JID]*types.GroupInfo{walkers: g}
	if err := f.a.Post(t.Context(), ch, groupPart(t, 1, "@88888888888888 and @55293492875486")); err != nil {
		t.Fatal(err)
	}
	if _, mentions := sentText(cli, 0); !slices.Equal(mentions, []string{dLID.String()}) {
		t.Errorf("mentioning %v; want the member alone", mentions)
	}
}

// At exactly membersFor+membersStaleFor the members read last are too old:
// a failed read sends the part untagged, and says so.
func TestMembersPastTheirStaleHourTagNobody(t *testing.T) {
	f, ch, cli := connected(t)
	cli.groups = map[types.JID]*types.GroupInfo{walkers: groupOf(false)}
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	f.a.now = func() time.Time { return now }
	if err := f.a.Post(t.Context(), ch, groupPart(t, 1, "@55293492875486 walk?")); err != nil {
		t.Fatal(err)
	}
	cli.groupErr = errors.New("rate limited")
	now = now.Add(membersFor + membersStaleFor)
	if err := f.a.Post(t.Context(), ch, groupPart(t, 2, "@55293492875486 walk?")); err != nil {
		t.Fatal(err)
	}
	if _, mentions := sentText(cli, 1); len(mentions) != 0 {
		t.Errorf("mentioning %v; want nobody", mentions)
	}
	if !strings.Contains(f.log.String(), "sent untagged") {
		t.Errorf("the untagged part was not said:\n%s", f.log.String())
	}
}

// A send the caller cancelled, as at shutdown, says nothing of the group.
func TestACancelledSendDoesNotWarn(t *testing.T) {
	f, ch, cli := connected(t)
	c := f.a.conn(ch)
	cli.groupErr = context.Canceled
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	part := gwa.Part{To: walkers.String(), Text: "@55293492875486 walk?"}
	if text, _ := f.a.tags(ctx, c, cli, walkers, part); text != part.Text {
		t.Errorf("sent %q", text)
	}
	if strings.Contains(f.log.String(), "members were not read") {
		t.Errorf("a cancelled send warned:\n%s", f.log.String())
	}
}

// Parts posted at once to one group, as its reads fail and then work, are
// each sent, and those after the wait tag.
func TestPartsToOneGroupAtOnceAsItsReadsFailAndRecover(t *testing.T) {
	f, ch, cli := connected(t)
	cli.groups = map[types.JID]*types.GroupInfo{walkers: groupOf(false)}
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	f.a.now = func() time.Time { return now }
	wave := func(from int, text string) {
		t.Helper()
		errs := make(chan error, 8)
		for i := range 8 {
			go func() { errs <- f.a.Post(t.Context(), ch, groupPart(t, from+i, text)) }()
		}
		for range 8 {
			if err := <-errs; err != nil {
				t.Fatal(err)
			}
		}
	}
	cli.mu.Lock()
	cli.groupErr = errors.New("rate limited")
	cli.mu.Unlock()
	wave(0, "@55293492875486 one")
	if n := strings.Count(f.log.String(), "members were not read"); n < 1 || n > 8 {
		t.Errorf("warned %d times for 8 parts at once; want between 1 and 8", n)
	}
	cli.mu.Lock()
	cli.groupErr = nil
	cli.mu.Unlock()
	now = now.Add(membersFailFor)
	wave(100, "@55293492875486 two")

	cli.mu.Lock()
	defer cli.mu.Unlock()
	if len(cli.sent) != 16 {
		t.Fatalf("sent %d parts; want 16", len(cli.sent))
	}
	for _, s := range cli.sent {
		ext := s.msg.GetExtendedTextMessage()
		tagged := len(ext.GetContextInfo().GetMentionedJID()) == 1
		if strings.HasSuffix(ext.GetText(), "two") != tagged {
			t.Errorf("%q tagged %v; want the second wave alone tagged", ext.GetText(), tagged)
		}
	}
}

// Parts posted at once to two groups each tag their own group's members.
func TestPartsToTwoGroupsAtOnceTagTheirOwn(t *testing.T) {
	f, ch, cli := connected(t)
	other := types.NewJID("120363000000000001", types.GroupServer)
	g := &types.GroupInfo{JID: other, Participants: []types.GroupParticipant{{JID: kLID, LID: kLID}}}
	cli.groups = map[types.JID]*types.GroupInfo{walkers: groupOf(false), other: g}
	errs := make(chan error, 2)
	for i, to := range []types.JID{walkers, other} {
		go func() {
			body, _ := json.Marshal(gwa.Part{ID: fmt.Sprintf("race-%d:0", i), To: to.String(), Text: "@55293492875486 @180204043514073"})
			errs <- f.a.Post(t.Context(), ch, gateway.OutboundRequest{URL: gwa.SendURL, Body: body})
		}()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	cli.mu.Lock()
	defer cli.mu.Unlock()
	for _, s := range cli.sent {
		want := []string{dLID.String(), kLID.String()}
		if s.to == other {
			want = []string{kLID.String()}
		}
		if got := s.msg.GetExtendedTextMessage().GetContextInfo().GetMentionedJID(); !slices.Equal(got, want) {
			t.Errorf("to %v mentioning %v, want %v", s.to, got, want)
		}
	}
}

// A failed read while another part read the members says they are what
// tagged, not an older list, nor nobody.
func TestAFailureWhileAnotherPartReadSaysSo(t *testing.T) {
	f, ch, cli := connected(t)
	c := f.a.conn(ch)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	f.a.now = func() time.Time { return now }
	cli.groupErr = errors.New("rate limited")
	cli.onGroup = func(context.Context) error {
		c.groups.put(walkers, membersOf(groupOf(false), now), now)
		return nil
	}
	if err := f.a.Post(t.Context(), ch, groupPart(t, 1, "@55293492875486 walk?")); err != nil {
		t.Fatal(err)
	}
	if _, mentions := sentText(cli, 0); !slices.Equal(mentions, []string{dLID.String()}) {
		t.Errorf("mentioning %v; want the member", mentions)
	}
	if !strings.Contains(f.log.String(), "another part just read") {
		t.Errorf("the warning does not say which members tagged:\n%s", f.log.String())
	}
}

// Everything a part does before its post, the pace, typing and a read of
// its group, and the longest post itself fit inside the lease it is sent
// under.
func TestAPartFitsItsLease(t *testing.T) {
	// A gigabyte is past the longest post's size; one far larger would
	// overflow the duration and prove nothing.
	longest := gateway.PostTimeout(1 << 30)
	if longest != time.Minute {
		t.Fatalf("the longest post takes %v; want the 1m cap, or this sum checks nothing", longest)
	}
	if took := chatGap + typingMax + typingJitter + membersReadFor + longest; took >= gateway.ReplyLease {
		t.Errorf("a part may take %v, past its %v lease", took, gateway.ReplyLease)
	}
}

// statusEdit is the part that edits the status message WhatsApp gave the id
// open, built by the adapter as the outbox does.
func statusEdit(t *testing.T, to, open, text string) gateway.OutboundRequest {
	t.Helper()
	req, err := gwa.New().(gateway.StatusEditor).EditStatus(gateway.Channel{}, gateway.OpenMessage{Ref: open, At: time.Now()}, gateway.Outbound{ //nolint:errcheck // it is a StatusEditor
		ID: "run-1:7", Session: gateway.Session{Ref: to, Kind: gateway.SessionDirect}, Kind: "event",
		Status: &gateway.Status{Lines: []gateway.StatusLine{{Text: text}}},
	}, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return req
}

// An edit of a status message replaces the message it names, after the
// pause any message to the chat waits, and shows nobody typing: nothing new
// appears.
func TestAStatusEditReplacesItsMessageWithoutTyping(t *testing.T) {
	f, ch, cli := connected(t)
	if err := f.a.Post(t.Context(), ch, part(t, gwa.Part{To: priya.String(), Text: "Looking."})); err != nil {
		t.Fatal(err)
	}
	f.slept = nil
	if err := f.a.Post(t.Context(), ch, statusEdit(t, priya.String(), "STATUS-1", "Looking. Found it.")); err != nil {
		t.Fatalf("Post: %v", err)
	}
	if len(cli.sent) != 2 {
		t.Fatalf("sent %d messages; want the post and its edit", len(cli.sent))
	}
	pm := cli.sent[1].msg.GetEditedMessage().GetMessage().GetProtocolMessage()
	if pm.GetType() != waE2E.ProtocolMessage_MESSAGE_EDIT || pm.GetKey().GetID() != "STATUS-1" || !pm.GetKey().GetFromMe() ||
		pm.GetEditedMessage().GetExtendedTextMessage().GetText() != "Looking. Found it." {
		t.Fatalf("sent %v; want an edit of STATUS-1 to the new words", cli.sent[1].msg)
	}
	if pm.GetEditedMessage().GetExtendedTextMessage().GetContextInfo().GetStanzaID() != "" {
		t.Error("the edit quotes a message; the one it edits keeps its own quote")
	}
	if len(cli.presences) != 2 {
		t.Errorf("presences %v; want the post's typing alone, none for the edit", cli.presences)
	}
	var total time.Duration
	for _, d := range f.slept {
		total += d
	}
	if total < chatGap-typing("Looking.", 0) {
		t.Errorf("the edit waited %v; want what the post's typing left of the %v gap", total, chatGap)
	}
}

// A part tells its request the id WhatsApp gave the message, so a status
// message is edited by it; a part found sent before tells the id it was
// sent with.
func TestAPartSaysWhereItLanded(t *testing.T) {
	f, ch, _ := connected(t)
	req := part(t, gwa.Part{To: priya.String(), Text: "once"})
	var landed []string
	req.Accepted = func(_ int, body []byte) error {
		landed = append(landed, string(body))
		return nil
	}
	for range 2 {
		if err := f.a.Post(t.Context(), ch, req); err != nil {
			t.Fatalf("Post: %v", err)
		}
	}
	if !slices.Equal(landed, []string{"SENT-1", "SENT-1"}) {
		t.Errorf("landed %q; want SENT-1, sent and then found sent", landed)
	}
}

// A row's edit retried after it went is not sent again; retried once lines
// were queued since, it draws them and is sent, so they are shown before
// the outbox marks them sent.
func TestARetriedEditIsSentWhenItDrawsMore(t *testing.T) {
	f, ch, cli := connected(t)
	for _, text := range []string{"Looking.", "Looking.", "Looking. Found it."} {
		if err := f.a.Post(t.Context(), ch, statusEdit(t, priya.String(), "STATUS-1", text)); err != nil {
			t.Fatalf("Post: %v", err)
		}
	}
	if len(cli.sent) != 2 {
		t.Fatalf("sent %d edits; want the first once and the one drawing more", len(cli.sent))
	}
	got := cli.sent[1].msg.GetEditedMessage().GetMessage().GetProtocolMessage().GetEditedMessage().GetExtendedTextMessage().GetText()
	if got != "Looking. Found it." {
		t.Errorf("the second edit says %q; want the line queued since", got)
	}
}

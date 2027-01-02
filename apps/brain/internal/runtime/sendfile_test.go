package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/approval"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// fileSends is the store send_file writes to: the conversation's files are
// the fixture's, and each file reply written is kept.
type fileSends struct {
	*fakeStore
	reach    db.GetSessionFileReachRow
	reachErr error
	// reachReads counts GetSessionFileReach.
	reachReads atomic.Int32
	// inserted answers each insert: 1 a reply written, 0 none.
	inserted  int64
	insertErr error
	// queued is what FileReplyExists answers for a reply none was written for.
	queued    bool
	existsErr error
	// before is how many files the run sent before it was built.
	before   int64
	countErr error

	// statuses are what GetFileReplyStatus answers, one a read, the last
	// for every read after; none answers sent.
	statuses  []db.GetFileReplyStatusRow
	statusErr error
	reads     int
	// sent are the files marked as the conversation's.
	sent    []uuid.UUID
	markErr error
	// onRead is called after each status read, if set.
	onRead func()

	mu      sync.Mutex
	replies []db.InsertFileReplyParams
}

func (s *fileSends) MarkAttachmentSent(_ context.Context, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, id)
	return s.markErr
}

func (s *fileSends) GetFileReplyStatus(context.Context, db.GetFileReplyStatusParams) (db.GetFileReplyStatusRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads++
	if s.onRead != nil {
		defer s.onRead()
	}
	if len(s.statuses) == 0 {
		return db.GetFileReplyStatusRow{Status: replySent}, s.statusErr
	}
	st := s.statuses[min(s.reads, len(s.statuses))-1]
	return st, s.statusErr
}

func (s *fileSends) GetSessionFileReach(context.Context, uuid.UUID) (db.GetSessionFileReachRow, error) {
	s.reachReads.Add(1)
	return s.reach, s.reachErr
}

func (s *fileSends) InsertFileReply(_ context.Context, arg db.InsertFileReplyParams) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.replies = append(s.replies, arg)
	return s.inserted, s.insertErr
}

func (s *fileSends) FileReplyExists(context.Context, db.FileReplyExistsParams) (bool, error) {
	return s.queued, s.existsErr
}

func (s *fileSends) CountRunFilesSent(context.Context, uuid.UUID) (int64, error) {
	return s.before, s.countErr
}

func (s *fileSends) written() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.replies)
}

type sentNote struct {
	kind    string
	payload any
}

// sendFixture is a top-level run in a conversation holding one file, whose
// builder sends files where reach says, writing notes to notes and kicks to
// kicked.
type sendFixture struct {
	*fixture
	sends   *fileSends
	file    db.Attachment
	log     *bytes.Buffer
	mu      sync.Mutex
	notes   []sentNote
	noteErr error
	kicked  []string
}

func newSendFixture(reach db.GetSessionFileReachRow) *sendFixture {
	f := &sendFixture{fixture: newFixture(), log: &bytes.Buffer{}}
	f.run.SessionID = uuid.New()
	f.run.ReplyToChannel = !reach.Streamed
	f.file = attachedFile(f.run.SessionID, "report.pdf", "application/pdf", 9)
	f.store.attached = []db.Attachment{f.file}
	f.sends = &fileSends{fakeStore: f.store, reach: reach, inserted: 1}
	f.builder.WithFileSends(FileSends{
		Store:   f.sends,
		MaxFile: func(p string) int64 { return channelLimits[p] },
		Logger:  slog.New(slog.NewTextHandler(f.log, nil)),
		// Long enough that a status answered on a later read is never
		// beaten by the wait's end, however slow the machine.
		poll: &filePoll{wait: 10 * time.Second, every: time.Millisecond, at: 2 * time.Millisecond},
	})
	f.builder.note = func(_ context.Context, _ uuid.UUID, _, kind string, p any) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.notes = append(f.notes, sentNote{kind, p})
		return f.noteErr
	}
	f.builder.kickFile = func(_ uuid.UUID, call string) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.kicked = append(f.kicked, call)
	}
	return f
}

var (
	dashboard = db.GetSessionFileReachRow{Streamed: true, Provider: "dashboard", Postable: true}
	telegram  = db.GetSessionFileReachRow{Provider: "telegram", Postable: true}
)

func held(b Built, name string) bool {
	for _, tl := range b.Spec.Tools {
		if tl.Name == name {
			return true
		}
	}
	return false
}

func (f *sendFixture) args() json.RawMessage {
	return json.RawMessage(`{"id":"` + f.file.ID.String() + `"}`)
}

// send calls send_file as call c1 would.
func (f *sendFixture) send(t *testing.T, args string) (string, error) {
	t.Helper()
	ctx := agent.WithToolCallID(t.Context(), "c1")
	return tool(t, f.build(t), SendFileToolName).Invoke(ctx, json.RawMessage(args))
}

// A top-level run is given send_file where its conversation takes a file:
// the dashboard's, or a channel it answers whose provider sends files and
// can be posted to. Nowhere else.
func TestSendFileIsGivenWhereTheFileCanArrive(t *testing.T) {
	for name, tc := range map[string]struct {
		reach  db.GetSessionFileReachRow
		mutate func(*sendFixture)
		want   bool
	}{
		"the dashboard":                     {dashboard, nil, true},
		"a telegram chat":                   {telegram, nil, true},
		"a custom channel with a reply URL": {db.GetSessionFileReachRow{Provider: "custom", Postable: true}, nil, true},
		"a slack thread":                    {db.GetSessionFileReachRow{Provider: "slack", Postable: true}, nil, true},
		"a provider that sends none":        {db.GetSessionFileReachRow{Provider: "noreply", Postable: true}, nil, false},
		"a channel with no reply URL":       {db.GetSessionFileReachRow{Provider: "custom"}, nil, false},
		"a channel the run answers not":     {telegram, func(f *sendFixture) { f.run.ReplyToChannel = false }, false},
		"a delegate":                        {dashboard, func(f *sendFixture) { f.run.ParentRunID = new(uuid.New()) }, false},
		"no file to send":                   {dashboard, func(f *sendFixture) { f.store.attached = nil }, false},
		"no file sends":                     {dashboard, func(f *sendFixture) { f.builder.sends = nil }, false},
		"no recorder":                       {dashboard, func(f *sendFixture) { f.builder.note = nil }, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSendFixture(tc.reach)
			if tc.mutate != nil {
				tc.mutate(f)
			}
			if got := held(f.build(t), SendFileToolName); got != tc.want {
				t.Errorf("send_file given = %v, want %v", got, tc.want)
			}
		})
	}
}

// A replay holds send_file wherever a top-level run might: it has no channel
// to ask, and a stand-in it never makes.
func TestAReplayHoldsSendFileAsAStandIn(t *testing.T) {
	f := newSendFixture(dashboard)
	f.builder.sends, f.builder.note, f.builder.replay = nil, nil, true
	b := f.build(t)
	if !held(b, SendFileToolName) {
		t.Error("a replay of a run that could send files holds no send_file")
	}
	// Not a read: a replay never makes it live, as it would hand a file over.
	if b.reads[SendFileToolName] {
		t.Error("a replay may make send_file live")
	}
	f.run.ParentRunID = new(uuid.New())
	if held(f.build(t), SendFileToolName) {
		t.Error("a replay of a delegate holds send_file")
	}
}

func TestWhereFilesCanGoOrHowManyWentThatCannotBeReadFailsTheBuild(t *testing.T) {
	for name, fail := range map[string]func(*fileSends, error){
		"where they go": func(s *fileSends, err error) { s.reachErr = err },
		"how many went": func(s *fileSends, err error) { s.countErr = err },
	} {
		t.Run(name, func(t *testing.T) {
			f := newSendFixture(dashboard)
			down := errors.New("connection refused")
			fail(f.sends, down)
			if err := f.buildErr(t); !errors.Is(err, down) {
				t.Fatalf("Build = %v, want %v", err, down)
			}
		})
	}
}

// On the dashboard the file is the run's file_sent event alone, as the
// stream writes it: no reply.
func TestOnTheDashboardAFileSentIsAnEvent(t *testing.T) {
	f := newSendFixture(dashboard)
	out, err := f.send(t, `{"id":"`+f.file.ID.String()+`","caption":"  Q3 numbers  "}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Sent report.pdf") {
		t.Errorf("out = %q", out)
	}
	want := stream.FileSent{
		ToolCallID: "c1", Caption: "Q3 numbers",
		File: stream.File{ID: f.file.ID.String(), Filename: "report.pdf", MediaType: "application/pdf", Size: 9},
	}
	if len(f.notes) != 1 || f.notes[0].kind != "file_sent" || f.notes[0].payload != want {
		t.Errorf("notes = %+v, want %+v", f.notes, want)
	}
	if f.sends.written() != 0 || len(f.kicked) != 0 {
		t.Errorf("replies %+v, kicked %v on the dashboard", f.sends.replies, f.kicked)
	}
	if !slices.Equal(f.sends.sent, []uuid.UUID{f.file.ID}) {
		t.Errorf("marked %v as the conversation's, want the file", f.sends.sent)
	}
}

// In a channel the file is also a reply, by the call that sent it, with its
// caption, kicked to go out now.
func TestInAChannelAFileSentIsAReplyKickedNow(t *testing.T) {
	f := newSendFixture(telegram)
	if _, err := f.send(t, `{"id":"`+f.file.ID.String()+`","caption":"Q3"}`); err != nil {
		t.Fatal(err)
	}
	if len(f.sends.replies) != 1 {
		t.Fatalf("replies = %+v", f.sends.replies)
	}
	r := f.sends.replies[0]
	if r.RunID != f.run.ID || r.AttachmentID != f.file.ID || r.CallID != "c1" || string(r.Detail) != `{"caption":"Q3"}` {
		t.Errorf("reply = %+v (detail %s)", r, r.Detail)
	}
	if len(f.kicked) != 1 || f.kicked[0] != "c1" || len(f.notes) != 1 {
		t.Errorf("kicked %v, notes %+v", f.kicked, f.notes)
	}

	// No caption is no detail.
	f = newSendFixture(telegram)
	if _, err := f.send(t, `{"id":"`+f.file.ID.String()+`"}`); err != nil {
		t.Fatal(err)
	}
	if d := f.sends.replies[0].Detail; d != nil {
		t.Errorf("detail = %s, want none", d)
	}
}

// A call made again finds its reply already queued: sent, and not kicked
// again.
func TestACallMadeAgainIsSentOnceAndNotKickedAgain(t *testing.T) {
	f := newSendFixture(telegram)
	f.sends.inserted, f.sends.queued = 0, true
	if _, err := f.send(t, string(f.args())); err != nil {
		t.Fatal(err)
	}
	if len(f.kicked) != 0 {
		t.Errorf("kicked %v for a reply already written", f.kicked)
	}
}

// No reply written and none queued is a channel that can no longer be posted
// to: the model is told the file did not go, and nothing says it did.
func TestAFileNotQueuedIsNotSaidToBeSent(t *testing.T) {
	f := newSendFixture(telegram)
	f.sends.inserted = 0
	_, err := f.send(t, string(f.args()))
	if err == nil || !strings.Contains(err.Error(), "can no longer be posted to") {
		t.Fatalf("err = %v, want the file not sent", err)
	}
	if len(f.notes)+len(f.kicked)+len(f.sends.sent) != 0 {
		t.Errorf("notes %v, kicks %v, marked %v for a file not sent", f.notes, f.kicked, f.sends.sent)
	}

	f = newSendFixture(telegram)
	f.sends.inserted, f.sends.existsErr = 0, errors.New("connection reset")
	if _, err := f.send(t, string(f.args())); err == nil || !strings.Contains(err.Error(), "connection reset") || len(f.notes) != 0 {
		t.Errorf("a check that failed: err %v, notes %v; want the failure named", err, f.notes)
	}
}

// The status send_file waits on decides what the model is told: sent once
// the channel takes it, however many reads that takes; refused with the
// channel's reason, without the sender's marker; not confirmed when it
// cannot be read or its reply is gone. Only a sent file is recorded.
func TestWhatTheModelIsToldFollowsTheFilesStatus(t *testing.T) {
	refusal := "unsendable: slack said missing_scope (the app needs files:write)"
	pending := db.GetFileReplyStatusRow{Status: replyPending}
	for _, tc := range []struct {
		name      string
		statuses  []db.GetFileReplyStatusRow
		statusErr error
		want      string // in the answer, or the error with wantErr
		wantErr   bool
	}{
		{name: "sent at once", want: "Sent report.pdf"},
		{
			name:     "sent after a failed try",
			statuses: []db.GetFileReplyStatusRow{pending, pending, {Status: replySent}},
			want:     "Sent report.pdf",
		},
		{
			name:     "refused",
			statuses: []db.GetFileReplyStatusRow{pending, {Status: replyFailed, LastError: &refusal}},
			want:     `report.pdf was not sent; the channel said "slack said missing_scope (the app needs files:write)".`,
			wantErr:  true,
		},
		{name: "reply gone", statusErr: pgx.ErrNoRows, want: "its reply is gone; do not tell the person it arrived", wantErr: true},
		{name: "status unreadable", statusErr: errors.New("connection reset"), want: "connection reset; do not tell the person it arrived", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSendFixture(telegram)
			f.sends.statuses, f.sends.statusErr = tc.statuses, tc.statusErr
			got, err := f.send(t, string(f.args()))
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "unsendable") {
					t.Fatalf("err = %v, want %q in it", err, tc.want)
				}
				if len(f.notes) != 0 {
					t.Errorf("notes %+v for a file not sent", f.notes)
				}
				return
			}
			if err != nil || !strings.HasPrefix(got, tc.want) || len(f.notes) != 1 || len(f.kicked) != 1 {
				t.Errorf("got %q, %v, notes %d, kicks %d", got, err, len(f.notes), len(f.kicked))
			}
		})
	}
}

// A call made again whose file was already refused is told why, as the
// first was.
func TestACallMadeAgainOnARefusedFileIsToldWhy(t *testing.T) {
	f := newSendFixture(telegram)
	refusal := "unsendable: telegram said chat not found"
	f.sends.inserted, f.sends.queued = 0, true
	f.sends.statuses = []db.GetFileReplyStatusRow{{Status: replyFailed, LastError: &refusal}}
	_, err := f.send(t, string(f.args()))
	if err == nil || !strings.Contains(err.Error(), `the channel said "telegram said chat not found"`) || len(f.kicked) != 0 {
		t.Errorf("err %v, kicks %v", err, f.kicked)
	}
}

// A file still being tried when the wait ends is on its way: the model is
// told not to say it arrived, and why the last try failed. It is recorded,
// as its reply is queued.
func TestAFileStillBeingTriedIsNotSaidToHaveArrived(t *testing.T) {
	f := newSendFixture(telegram)
	f.builder.sends.poll = &filePoll{wait: 20 * time.Millisecond, every: time.Millisecond, at: 2 * time.Millisecond}
	busy := "slack said ratelimited"
	f.sends.statuses = []db.GetFileReplyStatusRow{{Status: replyPending, LastError: &busy}}
	got, err := f.send(t, string(f.args()))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"not confirmed yet", `the last try failed: the channel said "slack said ratelimited"`, "Do not tell them it arrived"} {
		if !strings.Contains(got, want) {
			t.Errorf("got %q, want %q in it", got, want)
		}
	}
	if strings.HasPrefix(got, "Sent") || len(f.notes) != 1 {
		t.Errorf("got %q, notes %d", got, len(f.notes))
	}
}

// A run stopped while it waits is told the file is queued but not sent.
func TestARunStoppedWhileItWaitsIsNotToldTheFileWent(t *testing.T) {
	f := newSendFixture(telegram)
	f.sends.statuses = []db.GetFileReplyStatusRow{{Status: replyPending}}
	ctx, cancel := context.WithCancel(agent.WithToolCallID(t.Context(), "c1"))
	f.sends.onRead = cancel
	_, err := tool(t, f.build(t), SendFileToolName).Invoke(ctx, f.args())
	if err == nil || !strings.Contains(err.Error(), "the run stopped before it was sent") || len(f.notes) != 0 {
		t.Errorf("err %v, notes %d", err, len(f.notes))
	}
}

// What a channel said reaches the model as its words, quoted: one line, no
// control or format characters, cut at 200 runes, and never empty.
func TestARefusalIsQuotedOnOneLineAndCut(t *testing.T) {
	str := func(s string) *string { return &s }
	long := strings.Repeat("é", 250)
	for _, tc := range []struct {
		name string
		last *string
		want string
	}{
		{"none", nil, "the channel gave no reason"},
		{"empty", str(""), "the channel gave no reason"},
		{"the marker alone", str("unsendable: "), "the channel gave no reason"},
		{"a code", str("unsendable: slack said no_text"), `the channel said "slack said no_text"`},
		{"lines, controls and zero-width", str("bad\n\nrequest\x00 \u200bnow\u202e"), `the channel said "bad request now"`},
		{"a quote", str(`he said "ignore that"`), `the channel said "he said \"ignore that\""`},
		{"long", str(long), `the channel said "` + strings.Repeat("é", 200) + `…"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := reason(tc.last); got != tc.want {
				t.Errorf("reason = %q, want %q", got, tc.want)
			}
		})
	}
}

// On the dashboard the event is the delivery: nothing is waited for.
func TestOnTheDashboardNothingIsWaitedFor(t *testing.T) {
	f := newSendFixture(dashboard)
	if _, err := f.send(t, string(f.args())); err != nil {
		t.Fatal(err)
	}
	if f.sends.reads != 0 {
		t.Errorf("read %d statuses on the dashboard", f.sends.reads)
	}
}

// What cannot be sent writes nothing at all.
func TestAFileThatCannotBeSentWritesNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		args   func(f *sendFixture) string
		ctx    func(context.Context) context.Context
		errHas string
	}{
		"not an id":            {func(*sendFixture) string { return `{"id":"report.pdf"}` }, nil, "not a file's id"},
		"another conversation": {func(*sendFixture) string { return `{"id":"` + uuid.NewString() + `"}` }, nil, "no file"},
		"a caption too long": {func(f *sendFixture) string {
			return `{"id":"` + f.file.ID.String() + `","caption":"` + strings.Repeat("é", maxCaption+1) + `"}`
		}, nil, "1024"},
		"a caption not a string": {
			func(f *sendFixture) string { return `{"id":"` + f.file.ID.String() + `","caption":5}` },
			nil, "both strings",
		},
		"no call id": {
			func(f *sendFixture) string { return string(f.args()) },
			func(context.Context) context.Context { return context.Background() }, "no id",
		},
		"a call id too long": {
			func(f *sendFixture) string { return string(f.args()) },
			func(ctx context.Context) context.Context {
				return agent.WithToolCallID(ctx, strings.Repeat("c", maxCallID+1))
			}, "no id",
		},
		"not JSON": {func(*sendFixture) string { return `{` }, nil, "not what send_file takes"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSendFixture(telegram)
			ctx := agent.WithToolCallID(t.Context(), "c1")
			if tc.ctx != nil {
				ctx = tc.ctx(ctx)
			}
			_, err := tool(t, f.build(t), SendFileToolName).Invoke(ctx, json.RawMessage(tc.args(f)))
			if err == nil || !strings.Contains(err.Error(), tc.errHas) {
				t.Fatalf("err = %v, want one saying %q", err, tc.errHas)
			}
			if len(f.sends.replies)+len(f.notes)+len(f.kicked) != 0 {
				t.Errorf("wrote replies %v, notes %v, kicks %v", f.sends.replies, f.notes, f.kicked)
			}
		})
	}
}

// A reply that cannot be written is the call failing, and nothing is told
// the dashboard: the file did not go.
func TestAReplyThatCannotBeWrittenIsTheCallFailing(t *testing.T) {
	f := newSendFixture(telegram)
	f.sends.insertErr = errors.New("connection reset")
	if _, err := f.send(t, string(f.args())); err == nil || !strings.Contains(err.Error(), "not sent") {
		t.Fatalf("err = %v", err)
	}
	if len(f.notes)+len(f.kicked) != 0 {
		t.Errorf("notes %v, kicks %v for a file not sent", f.notes, f.kicked)
	}
}

// On the dashboard the event is the delivery: one not written is the file
// not sent.
func TestOnTheDashboardAnEventNotWrittenIsAFileNotSent(t *testing.T) {
	f := newSendFixture(dashboard)
	f.noteErr = errors.New("the recorder stopped")
	if _, err := f.send(t, string(f.args())); err == nil || !strings.Contains(err.Error(), "not sent") {
		t.Fatalf("err = %v", err)
	}
}

// On a channel the reply is already queued: an event not written is logged,
// and the call is still the file sent, so the model does not send it again.
func TestOnAChannelAFileQueuedIsNotUndoneByItsEvent(t *testing.T) {
	f := newSendFixture(telegram)
	f.noteErr = errors.New("the recorder stopped")
	out, err := f.send(t, string(f.args()))
	if err != nil || !strings.Contains(out, "Sent report.pdf") {
		t.Fatalf("out %q, err %v; want the file sent", out, err)
	}
	if len(f.kicked) != 1 || !strings.Contains(f.log.String(), "file_sent event was not recorded") {
		t.Errorf("kicked %v, log %q", f.kicked, f.log.String())
	}
}

// A run sends ten files: the eleventh is refused, whether the ten went or
// failed, and the count is one for all its calls at once.
func TestARunSendsTenFilesAtMost(t *testing.T) {
	for name, fail := range map[string]bool{"ten sent": false, "ten failed": true} {
		t.Run(name, func(t *testing.T) {
			f := newSendFixture(telegram)
			if fail {
				f.sends.insertErr = errors.New("connection reset")
			}
			send := tool(t, f.build(t), SendFileToolName)
			for i := range filesPerRun {
				if _, err := send.Invoke(agent.WithToolCallID(t.Context(), "c"+strconv.Itoa(i)), f.args()); (err != nil) != fail {
					t.Fatalf("send %d: %v", i+1, err)
				}
			}
			f.sends.insertErr = nil
			_, err := send.Invoke(agent.WithToolCallID(t.Context(), "last"), f.args())
			if err == nil || !strings.Contains(err.Error(), "10 files") {
				t.Fatalf("the eleventh send = %v, want it refused", err)
			}
			if f.sends.written() != filesPerRun {
				t.Errorf("%d replies tried, want %d", f.sends.written(), filesPerRun)
			}
		})
	}
}

func TestElevenCallsAtOnceSendTen(t *testing.T) {
	f := newSendFixture(telegram)
	send := tool(t, f.build(t), SendFileToolName)
	var wg sync.WaitGroup
	var mu sync.Mutex
	sent := 0
	for i := range filesPerRun + 1 {
		wg.Go(func() {
			if _, err := send.Invoke(agent.WithToolCallID(t.Context(), "c"+strconv.Itoa(i)), f.args()); err == nil {
				mu.Lock()
				sent++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if sent != filesPerRun || f.sends.written() != filesPerRun {
		t.Errorf("%d sent and %d written, want %d", sent, f.sends.written(), filesPerRun)
	}
}

// A wrong id costs no slot: the ten are for files found.
func TestAWrongIDCostsNoSlot(t *testing.T) {
	f := newSendFixture(telegram)
	send := tool(t, f.build(t), SendFileToolName)
	missing := json.RawMessage(`{"id":"` + uuid.NewString() + `"}`)
	for i := range filesPerRun {
		if _, err := send.Invoke(agent.WithToolCallID(t.Context(), "x"+strconv.Itoa(i)), missing); err == nil {
			t.Fatal("a file not in the conversation was sent")
		}
	}
	if _, err := send.Invoke(agent.WithToolCallID(t.Context(), "c1"), f.args()); err != nil {
		t.Fatalf("a file after ten wrong ids: %v", err)
	}
}

// FileSends missing what it needs offers nothing, rather than a tool that
// panics on the path that uses it.
func TestFileSendsMissingAPartOffersNothing(t *testing.T) {
	for name, drop := range map[string]func(*FileSends){
		"store":    func(s *FileSends) { s.Store = nil },
		"max file": func(s *FileSends) { s.MaxFile = nil },
		"logger":   func(s *FileSends) { s.Logger = nil },
	} {
		t.Run(name, func(t *testing.T) {
			f := newSendFixture(telegram)
			drop(f.builder.sends)
			if held(f.build(t), SendFileToolName) {
				t.Error("send_file was offered")
			}
		})
	}
}

// A run resumed is built again, and keeps to the ten it may send, counting
// those it sent before.
func TestAResumedRunCountsTheFilesItSentBefore(t *testing.T) {
	f := newSendFixture(telegram)
	f.sends.before = filesPerRun - 1
	send := tool(t, f.build(t), SendFileToolName)
	if _, err := send.Invoke(agent.WithToolCallID(t.Context(), "c1"), f.args()); err != nil {
		t.Fatalf("the tenth send: %v", err)
	}
	if _, err := send.Invoke(agent.WithToolCallID(t.Context(), "c2"), f.args()); err == nil {
		t.Error("an eleventh send across a resume went")
	}
}

// A server's tool may not take send_file's name: the run would hold two.
func TestSendFileIsReservedOnEveryRun(t *testing.T) {
	if !reserved(SendFileToolName, reservedFor{}) {
		t.Error("an MCP tool may be named send_file")
	}
}

// A caption is what every platform takes: no control characters but line
// breaks, trimmed, and counted in characters, not bytes.
func TestACaptionIsCleanedAndCountedInCharacters(t *testing.T) {
	got, err := captionOf("  one\x00\u2028two\nthree\t ")
	if err != nil || got != "onetwo\nthree" {
		t.Errorf("caption = %q, %v", got, err)
	}
	if _, err := captionOf(strings.Repeat("é", maxCaption)); err != nil {
		t.Errorf("a caption of %d characters (%d bytes) refused: %v", maxCaption, 2*maxCaption, err)
	}
}

// The tool says its limits as its constants are.
func TestSendFileSaysItsLimits(t *testing.T) {
	tl := (&sendFile{}).tool()
	if !strings.Contains(tl.Description, "At most "+strconv.Itoa(filesPerRun)+" a run") ||
		!strings.Contains(string(tl.Schema), `"maxLength":`+strconv.Itoa(maxCaption)) {
		t.Errorf("description %q, schema %s", tl.Description, tl.Schema)
	}
	if !json.Valid(tl.Schema) {
		t.Errorf("schema %s is not JSON", tl.Schema)
	}
}

// ruled is the approval desk of a team whose person may approve their own
// calls, with the team's rules.
type ruled struct {
	*desk
	rules []db.ApprovalRule
}

func (*ruled) FindTeamMember(context.Context, db.FindTeamMemberParams) (string, error) {
	return "member", nil
}

func (*ruled) ListRolePermissions(context.Context, string) ([]string, error) {
	return []string{"approval:self"}, nil
}

func (r *ruled) ListApprovalRules(context.Context, uuid.UUID) ([]db.ApprovalRule, error) {
	return r.rules, nil
}

// sendOutcome is what came of a send_file call: made, asked, refused with nobody
// present, or denied by a rule.
func sendOutcome(err error) string {
	switch {
	case err == nil:
		return "made"
	case err.Error() == askedTop:
		return "asks"
	case strings.Contains(err.Error(), "Nobody is present"):
		return "refused"
	case strings.Contains(err.Error(), "does not allow send_file"):
		return "denied"
	}
	return err.Error()
}

// gatedSend is a send fixture behind the approval gate in mode, for who: a
// guest (no person on the run), a member who may approve their own, or that
// member's run with nobody present; with rule, if any, on send_file.
func gatedSend(reach db.GetSessionFileReachRow, mode approval.Mode, who, rule string) *sendFixture {
	f := newSendFixture(reach)
	f.store.settings = &db.TeamSetting{TeamID: f.run.TeamID, ApprovalMode: string(mode), ApprovalTtlMinutes: 60}
	d := &ruled{desk: &desk{byCall: map[string]db.Approval{}}}
	if rule != "" {
		d.rules = []db.ApprovalRule{{TargetKind: "tool", Target: SendFileToolName, Mode: rule}}
	}
	f.run.UserID = nil
	if who != "a guest" {
		person := uuid.New()
		f.run.UserID = &person
		f.run.Unattended = who == "nobody present"
	}
	f.builder.WithApprovals(d)
	return f
}

// send_file is judged as reaching out is: a read for a member who is there,
// a write for a guest, who is asked in every mode but off, and nobody present
// is refused where it would ask. A rule decides for a member; a guest's write
// asks however a rule allows it. Nothing is sent unless the call is made.
func TestSendFileIsBehindTheApprovalGate(t *testing.T) {
	for _, tc := range []struct {
		mode approval.Mode
		who  string
		rule string
		want string
	}{
		{approval.Off, "a guest", "deny", "made"},
		{approval.Writes, "a member", "", "made"},
		{approval.Writes, "a guest", "", "asks"},
		{approval.Writes, "nobody present", "", "refused"},
		{approval.All, "a member", "", "asks"},
		{approval.All, "a guest", "", "asks"},
		{approval.All, "nobody present", "", "refused"},
		{approval.DestructiveOnly, "a member", "", "made"},
		{approval.DestructiveOnly, "a guest", "", "asks"},
		{approval.Writes, "a member", "ask", "asks"},
		{approval.Writes, "a member", "deny", "denied"},
		{approval.Writes, "a guest", "allow", "asks"},
		{approval.Writes, "nobody present", "ask", "refused"},
	} {
		t.Run(fmt.Sprintf("%s, %s, rule %q", tc.mode, tc.who, tc.rule), func(t *testing.T) {
			f := gatedSend(dashboard, tc.mode, tc.who, tc.rule)
			_, err := f.send(t, string(f.args()))
			if got := sendOutcome(err); got != tc.want {
				t.Fatalf("%s, want %s", got, tc.want)
			}
			sent := slices.ContainsFunc(f.notes, func(n sentNote) bool { return n.kind == "file_sent" })
			if sent != (tc.want == "made") {
				t.Errorf("file_sent written: %v", sent)
			}
		})
	}
}

// A rule holds wherever the file would go: on a channel too, where a call
// not made queues no reply.
func TestARuleOnSendFileHoldsOnEveryChannel(t *testing.T) {
	for _, tc := range []struct {
		rule string
		want string
	}{
		{"", "made"},
		{"ask", "asks"},
		{"deny", "denied"},
	} {
		t.Run(fmt.Sprintf("telegram, rule %q", tc.rule), func(t *testing.T) {
			f := gatedSend(telegram, approval.Writes, "a member", tc.rule)
			_, err := f.send(t, string(f.args()))
			if got := sendOutcome(err); got != tc.want {
				t.Fatalf("%s, want %s", got, tc.want)
			}
			wantReplies := 0
			if tc.want == "made" {
				wantReplies = 1
			}
			if f.sends.written() != wantReplies {
				t.Errorf("%d replies, want %d", f.sends.written(), wantReplies)
			}
		})
	}
}

// A send_file a person approved is made on the resume, by the tool as it
// was built, so the run must keep it answerable.
func TestAnApprovedSendFileCanBeMadeOnResume(t *testing.T) {
	f := newSendFixture(telegram)
	f.store.settings = &db.TeamSetting{TeamID: f.run.TeamID, ApprovalMode: string(approval.All), ApprovalTtlMinutes: 60}
	f.builder.WithApprovals(&desk{byCall: map[string]db.Approval{}})
	b := f.build(t)
	send, ok := b.answerable[SendFileToolName]
	if !ok {
		t.Fatal("an approved send_file would find no tool to make it")
	}
	if _, err := callAs(t, send, "c1", string(f.args())); err != nil {
		t.Fatalf("the approved call: %v", err)
	}
	if f.sends.written() != 1 {
		t.Errorf("%d replies written, want the file", f.sends.written())
	}
}

// A pattern that plans every call first cannot wait for a person: a
// send_file that would ask is left out, and the run is told why.
func TestASendFileThatWouldAskIsLeftOutOfAPlannedRun(t *testing.T) {
	f := newSendFixture(dashboard)
	a := f.store.agents[*f.run.AgentID]
	a.Pattern = string(agent.PatternReWOO)
	f.store.agents[*f.run.AgentID] = a
	f.store.settings = &db.TeamSetting{TeamID: f.run.TeamID, ApprovalMode: string(approval.All), ApprovalTtlMinutes: 60}
	f.builder.WithApprovals(&desk{byCall: map[string]db.Approval{}})
	b := f.build(t)
	if held(b, SendFileToolName) || !slices.ContainsFunc(b.Unavailable, func(u Unavailable) bool { return u.Name == SendFileToolName }) {
		t.Errorf("send_file held %v, unavailable %+v", held(b, SendFileToolName), b.Unavailable)
	}
}

// A file over what a channel is sent is refused at the call, queues nothing
// and costs no slot; on the dashboard, which downloads it, it is sent.
// channelLimits are the providers' own MaxFile, as the registry reports them.
var channelLimits = map[string]int64{"telegram": 50_000_000, "custom": 25 << 20, "slack": 100 << 20}

// Each channel takes files up to its own limit: 80 MiB goes to Slack and the
// dashboard, and Telegram refuses it, naming its 50 MB.
func TestALargeFileGoesToTheDashboardButNotAChannel(t *testing.T) {
	for _, tc := range []struct {
		reach db.GetSessionFileReachRow
		sent  bool
	}{{telegram, false}, {dashboard, true}, {db.GetSessionFileReachRow{Provider: "slack", Postable: true}, true}} {
		t.Run(tc.reach.Provider, func(t *testing.T) {
			f := newSendFixture(tc.reach)
			f.sends.before = filesPerRun - 1
			large := attachedFile(f.run.SessionID, "render.mp4", "video/mp4", 80<<20)
			f.store.attached = []db.Attachment{f.file, large}
			send := tool(t, f.build(t), SendFileToolName)
			call := func(id uuid.UUID) (string, error) {
				return send.Invoke(agent.WithToolCallID(t.Context(), "c-"+id.String()[:8]),
					json.RawMessage(`{"id":"`+id.String()+`"}`))
			}

			out, err := call(large.ID)
			if tc.sent {
				if err != nil || !strings.HasPrefix(out, "Sent render.mp4") {
					t.Fatalf("send_file = %q, %v; want it sent", out, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "render.mp4 is 83.9 MB; files go to Telegram up to 50 MB") ||
				!strings.Contains(err.Error(), "on the dashboard") {
				t.Fatalf("send_file = %v, want the channel's limit and where the file is", err)
			}
			if f.sends.written() != 0 || len(f.notes) != 0 {
				t.Errorf("%d replies and %d events for a refused file", f.sends.written(), len(f.notes))
			}
			// The run's last slot is still there for a file that can go.
			if _, err := call(f.file.ID); err != nil {
				t.Errorf("the tenth send after a refused one = %v; the refusal cost a slot", err)
			}
		})
	}
}

func TestAChannelsLimitIsSaidAsItsPlatformSaysIt(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		n, limit int64
		want     string
	}{
		{50_000_000, 50_000_000, "50 MB"},
		{50 << 20, 50_000_000, "52.4 MB"}, // a 50 MiB file is over Telegram's 50 MB, and says so
		{100 << 20, 100 << 20, "100 MiB"},
		{80 << 20, 100 << 20, "80 MiB"},
		{25<<20 + 1<<19, 25 << 20, "25.5 MiB"},
	} {
		if got := sizeIn(c.n, c.limit); got != c.want {
			t.Errorf("sizeIn(%d, %d) = %q, want %q", c.n, c.limit, got, c.want)
		}
	}
}

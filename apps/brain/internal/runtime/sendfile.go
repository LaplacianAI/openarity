package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

const (
	// SendFileToolName hands the person a file of the conversation.
	SendFileToolName = "send_file"

	// filesPerRun is how many files one run hands its person: past it a run
	// is sending a folder, not answering.
	filesPerRun = 10
	// maxCaption is Telegram's caption, the shortest a platform takes.
	maxCaption = 1024

	// maxRefusal is the most of a channel's refusal the model is told, in
	// runes: enough for any platform's error, short enough that a provider's
	// free text cannot fill the prompt.
	maxRefusal = 200

	// What became of a file reply, as replies_status_known has it.
	replyPending = "pending"
	replySent    = "sent"
	replyFailed  = "failed"
)

// filePoll is how send_file waits for a channel's answer to a file: up to
// wait, looking first after every, then less often, up to at most. It polls
// rather than being told: the sender runs in any worker, and a file takes a
// few reads.
type filePoll struct {
	wait, every, at time.Duration
}

// defaultFilePoll waits long enough for an upload of a few megabytes and
// short enough to keep the run moving.
var defaultFilePoll = filePoll{wait: 20 * time.Second, every: 250 * time.Millisecond, at: time.Second}

// FileSendStore is what handing a person a file takes: the file, looked up
// within the conversation, and the reply that posts it to a channel.
type FileSendStore interface {
	GetAttachmentInSession(ctx context.Context, arg db.GetAttachmentInSessionParams) (db.Attachment, error)
	MarkAttachmentSent(ctx context.Context, id uuid.UUID) error
	InsertFileReply(ctx context.Context, arg db.InsertFileReplyParams) (int64, error)
	FileReplyExists(ctx context.Context, arg db.FileReplyExistsParams) (bool, error)
	GetFileReplyStatus(ctx context.Context, arg db.GetFileReplyStatusParams) (db.GetFileReplyStatusRow, error)
	CountRunFilesSent(ctx context.Context, runID uuid.UUID) (int64, error)
	GetSessionFileReach(ctx context.Context, sessionID uuid.UUID) (db.GetSessionFileReachRow, error)
}

// FileSends is where a run's files can go. Store, MaxFile and Logger are
// required: MaxFile is the most a channel provider takes, in bytes, 0 for
// one that sends no files, and the gateway's registry answers it. Logger
// hears of a file sent whose event was not recorded; with any missing,
// nothing is offered.
type FileSends struct {
	Store FileSendStore
	// MaxFile is the most a provider's channel takes, in bytes: 0 for one
	// that sends no files.
	MaxFile func(provider string) int64
	// Pictures is whether a provider's chat is sent a chart's picture by
	// show; nil sends none.
	Pictures func(provider string) bool
	Logger   *slog.Logger
	// poll stands in for defaultFilePoll in a test.
	poll *filePoll
}

// sendFile is the tool. toChannel is a run answering a channel, whose file
// is also a reply; a conversation read on its stream has the event alone.
// note writes the run event and kick has a channel's reply sent now. With no
// store, as in a replay, the tool is a stand-in that is never made.
type sendFile struct {
	store     FileSendStore
	logger    *slog.Logger
	run       db.Run
	toChannel bool
	provider  string // the channel's, when toChannel
	maxFile   int64  // the most the channel takes, when toChannel
	note      func(ctx context.Context, kind string, payload any) error
	kick      func(callID string)
	poll      filePoll
	// sent counts this attempt's tries at a file that was found, on top of
	// the files sent before a resume.
	sent atomic.Int64
}

func (s *sendFile) tool() agent.Tool {
	return agent.Tool{
		Name: SendFileToolName,
		Description: fmt.Sprintf("Send the person a file of this conversation, by the id %s or a tool gave: "+
			"it reaches them as a file, in this conversation, before your answer. "+
			"Use it when they want the file itself; say what is in it in your answer. At most %d a run.",
			AttachmentsToolName, filesPerRun),
		Schema: json.RawMessage(fmt.Sprintf(`{"type":"object","properties":{`+
			`"id":{"type":"string","description":"the file's id"},`+
			`"caption":{"type":"string","maxLength":%d,"description":"a line sent with the file, if any"}},`+
			`"required":["id"],"additionalProperties":false}`, maxCaption)),
		Invoke: s.invoke,
	}
}

func (s *sendFile) invoke(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct {
		ID      string `json:"id"`
		Caption string `json:"caption"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return "", fmt.Errorf("the arguments are not what %s takes, an id and a caption, both strings: %w", SendFileToolName, err)
	}
	id, err := uuid.Parse(strings.TrimSpace(a.ID))
	if err != nil {
		return "", fmt.Errorf("%q is not a file's id; %s lists them", a.ID, AttachmentsToolName)
	}
	caption, err := captionOf(a.Caption)
	if err != nil {
		return "", err
	}
	call := agent.ToolCallID(ctx)
	if call == "" || len(call) > maxCallID {
		return "", errors.New("this call has no id the reply can be kept by, so the file was not sent")
	}
	row, err := s.store.GetAttachmentInSession(ctx, db.GetAttachmentInSessionParams{ID: id, SessionID: s.run.SessionID, Reader: &s.run.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("there is no file %s in this conversation; %s lists them", id, AttachmentsToolName)
	}
	if err != nil {
		return "", fmt.Errorf("reading file %s: %w", id, err)
	}
	// A file over what the channel takes is refused before it is queued,
	// and costs no slot: it would fail the same way every time.
	if s.toChannel && row.SizeBytes > s.maxFile {
		return "", fmt.Errorf("%s is %s; files go to %s up to %s, so it was not sent. "+
			"It is in this conversation on the dashboard; say so, and what is in it",
			row.Filename, sizeIn(row.SizeBytes, s.maxFile), channelName(s.provider), sizeIn(s.maxFile, s.maxFile))
	}
	// Counted once the file is found, so a wrong id costs no slot; a send that
	// then fails still does, so a channel that is down is not tried an
	// eleventh time.
	if s.sent.Add(1) > filesPerRun {
		return "", fmt.Errorf("this run has tried to send %d files, the most one run sends; say where the rest are instead", filesPerRun)
	}

	said := fmt.Sprintf("Sent %s (%s, %s) to the person.", row.Filename, row.MediaType, sizeOf(row.SizeBytes))
	if s.toChannel {
		if err := s.post(ctx, call, id, caption); err != nil {
			return "", err
		}
		// Queued is not sent: the channel may still refuse the file, and
		// a model told it went says so to a person who never gets it.
		if said, err = s.outcome(ctx, call, row.Filename, said); err != nil {
			return "", err
		}
	}
	// A file not confirmed yet is still recorded: its reply is queued and
	// the sender keeps trying, so the conversation holds it as sent, while
	// the model is told not to say it arrived.
	event := stream.FileSent{
		ToolCallID: call, Caption: caption,
		File: stream.File{ID: row.ID.String(), Filename: row.Filename, MediaType: row.MediaType, Size: row.SizeBytes},
	}
	if err := s.note(ctx, "file_sent", event); err != nil {
		// On the dashboard the event is the delivery, so without it nothing
		// was sent. On a channel the reply is already queued: failing the
		// call would have the model send it again under a new call.
		if !s.toChannel {
			return "", fmt.Errorf("the file was not sent: %w", err)
		}
		s.logger.WarnContext(ctx, "file sent; its file_sent event was not recorded",
			"run", s.run.ID, "call", call, "err", err.Error())
	}
	// In the conversation now, so any of its agents' work may open it. One it
	// fails to mark opens for this run's alone, as before it was sent.
	if err := s.store.MarkAttachmentSent(ctx, id); err != nil {
		s.logger.WarnContext(ctx, "a sent file was not marked as the conversation's", "run", s.run.ID, "file", id, "err", err.Error())
	}
	return said, nil
}

// outcome waits for the channel's answer to the call's file reply. Sent is
// sent; one given up is an error naming the channel's reason, so the model
// tells the person instead of telling them it went; one still being tried
// when the wait ends is on its way, and the model is told not to say it
// arrived.
func (s *sendFile) outcome(ctx context.Context, call, name, sent string) (string, error) {
	end := time.NewTimer(s.poll.wait)
	defer end.Stop()
	every := s.poll.every
	for {
		st, err := s.store.GetFileReplyStatus(ctx, db.GetFileReplyStatusParams{RunID: s.run.ID, CallID: call})
		if errors.Is(err, pgx.ErrNoRows) {
			return "", fmt.Errorf("%s could not be confirmed: its reply is gone; do not tell the person it arrived", name)
		}
		if err != nil {
			return "", fmt.Errorf("%s could not be confirmed: %w; do not tell the person it arrived", name, err)
		}
		switch st.Status {
		case replySent:
			return sent, nil
		case replyFailed:
			return "", fmt.Errorf("%s was not sent; %s. It is in this conversation on the dashboard: "+
				"tell the person it did not reach them, and why", name, reason(st.LastError))
		}
		// Pending, or a status this does not know: no answer yet.
		wait := time.NewTimer(every)
		select {
		case <-ctx.Done():
			wait.Stop()
			return "", fmt.Errorf("%s was queued, but the run stopped before it was sent: %w", name, ctx.Err())
		case <-end.C:
			wait.Stop()
			msg := fmt.Sprintf("%s is on its way to the person but not confirmed yet", name)
			if st.LastError != nil {
				msg += "; the last try failed: " + reason(st.LastError)
			}
			return msg + ". Do not tell them it arrived; say it is being sent.", nil
		case <-wait.C:
		}
		every = min(every*2, s.poll.at)
	}
}

// reason is a reply's last error as the model is told it: the channel's own
// words, from a provider's free text as much as a code, so on one line,
// with no control or format characters, cut short, and quoted as what the
// channel said rather than words to the model. The sender's ErrUnsendable
// prefix marks a give-up, which failed already says.
func reason(last *string) string {
	if last == nil {
		return "the channel gave no reason"
	}
	text := strings.TrimSpace(strings.TrimPrefix(oneLine(unformatted(*last)), gateway.ErrUnsendable.Error()+":"))
	if r := []rune(text); len(r) > maxRefusal {
		text = strings.TrimSpace(string(r[:maxRefusal])) + "…"
	}
	if text == "" {
		return "the channel gave no reason"
	}
	return fmt.Sprintf("the channel said %q", text)
}

// unformatted is s without control or format characters (zero-width, bidi),
// a line break and a tab kept as the white space oneLine joins.
func unformatted(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
}

// post queues the file for the run's channel and has it sent now. None
// written is the same call made again, already queued, or a channel that can
// no longer be posted to, which the model is told rather than told it went.
func (s *sendFile) post(ctx context.Context, call string, id uuid.UUID, caption string) error {
	var detail []byte
	if caption != "" {
		// A struct of one string: Marshal cannot fail.
		detail, _ = json.Marshal(struct {
			Caption string `json:"caption"`
		}{caption})
	}
	n, err := s.store.InsertFileReply(ctx, db.InsertFileReplyParams{
		RunID: s.run.ID, AttachmentID: id, CallID: call, Detail: detail,
	})
	if err != nil {
		return fmt.Errorf("the file was not sent: %w", err)
	}
	if n > 0 {
		if s.kick != nil {
			s.kick(call)
		}
		return nil
	}
	queued, err := s.store.FileReplyExists(ctx, db.FileReplyExistsParams{RunID: s.run.ID, CallID: call})
	if err != nil {
		return fmt.Errorf("the file was not sent: %w", err)
	}
	if !queued {
		return errors.New("the file was not sent: this conversation can no longer be posted to; say so in your answer")
	}
	return nil
}

// captionOf is the caption as a platform takes it: one paragraph or a few,
// no control characters but line breaks, and short enough for every one.
func captionOf(s string) (string, error) {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\n' || !unicode.IsControl(r) && r != '\u2028' && r != '\u2029' {
			return r
		}
		return -1
	}, s))
	if n := utf8.RuneCountInString(s); n > maxCaption {
		return "", fmt.Errorf("the caption is %d characters; a file's is %d at most, so say the rest in your answer", n, maxCaption)
	}
	return s, nil
}

// fileReach is where a run's conversation's files can go, read once a build
// however many of its tools ask: send_file, and show for a chart's picture.
type fileReach func() (db.GetSessionFileReachRow, error)

// fileReachFor reads where run's files can go when first asked; nil with
// nowhere to read it from.
func (b *Builder) fileReachFor(ctx context.Context, run db.Run) fileReach {
	if b.sends == nil || b.sends.Store == nil {
		return nil
	}
	return sync.OnceValues(func() (db.GetSessionFileReachRow, error) {
		return b.sends.Store.GetSessionFileReach(ctx, run.SessionID)
	})
}

// postsFiles is whether a file run sends is posted to its channel's chat: a
// run answering a channel that posts back, whose provider takes files.
func postsFiles(run db.Run, reach db.GetSessionFileReachRow, maxFile int64) bool {
	return run.ReplyToChannel && reach.Postable && maxFile > 0
}

// sendFileFor is the tool for a run, when it can hand its person a file: a
// top-level run, as only it answers the conversation, whose conversation is
// read on its stream or whose channel posts files back. A replay holds a
// stand-in wherever a top-level run might, as it has no channel to ask.
func (b *Builder) sendFileFor(ctx context.Context, run db.Run, l Lineage, files fileReach) (agent.Tool, bool, error) {
	if !isTopLevel(run) {
		return agent.Tool{}, false, nil
	}
	if b.replay {
		return (&sendFile{run: run}).tool(), true, nil
	}
	if files == nil || b.sends.MaxFile == nil || b.sends.Logger == nil || b.note == nil {
		return agent.Tool{}, false, nil
	}
	reach, err := files()
	if err != nil {
		return agent.Tool{}, false, fmt.Errorf("reading where the conversation's files can go: %w", err)
	}
	toChannel := !reach.Streamed
	maxFile := b.sends.MaxFile(reach.Provider)
	if toChannel && !postsFiles(run, reach, maxFile) {
		return agent.Tool{}, false, nil
	}
	// A resumed run is built again: it keeps to the ten it may send.
	sent, err := b.sends.Store.CountRunFilesSent(ctx, run.ID)
	if err != nil {
		return agent.Tool{}, false, fmt.Errorf("reading how many files the run has sent: %w", err)
	}
	s := &sendFile{
		store: b.sends.Store, logger: b.sends.Logger, run: run, toChannel: toChannel, provider: reach.Provider, maxFile: maxFile,
		poll: defaultFilePoll,
		note: func(ctx context.Context, kind string, p any) error { return b.note(ctx, run.ID, l.Worker, kind, p) },
	}
	s.sent.Store(sent)
	if b.sends.poll != nil {
		s.poll = *b.sends.poll
	}
	if b.kickFile != nil {
		s.kick = func(call string) { b.kickFile(run.ID, call) }
	}
	return s.tool(), true, nil
}

// sizeIn is n bytes in the unit a channel's limit is said in, as its
// platform says it: Telegram's 50 MB in MB, a limit in MiB in MiB, so a file
// and its limit compare at a glance (a 50 MiB file is 52.4 MB, over 50 MB).
func sizeIn(n, limit int64) string {
	unit, per := "MiB", float64(1<<20)
	if limit%1_000_000 == 0 {
		unit, per = "MB", 1_000_000
	}
	v := float64(n) / per
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d %s", int64(v), unit)
	}
	return fmt.Sprintf("%.1f %s", v, unit)
}

// channelName is a channel's provider as a person names it.
func channelName(provider string) string {
	switch provider {
	case "telegram":
		return "Telegram"
	case "whatsapp":
		return "WhatsApp"
	case "slack":
		return "Slack"
	}
	return "this channel"
}

package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox"
	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox/roomfile"
	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox/workroom"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

const (
	// PutFileToolName puts a file of the conversation into the workspace,
	// the way back of keep_file.
	PutFileToolName = "put_file"
	// putPerRun is how many files one run puts: keep_file's twenty.
	putPerRun = keptPerRun
)

// FileOpener reads a stored file as it is sent: the attachment store, which
// decrypts it a chunk at a time.
type FileOpener interface {
	Open(ctx context.Context, teamID uuid.UUID, key string) (io.ReadCloser, error)
}

// WorkspaceFiles lets a run with a workspace put a file of its conversation
// in it. Opener reads the file; Logger hears what failed on the brain's
// side, which the model is told only in plain words. Both are required.
type WorkspaceFiles struct {
	Opener FileOpener
	Logger *slog.Logger
}

// WithWorkspaceFiles gives runs with a workspace put_file. Without it, or
// with a part missing, no run has it.
func (b *Builder) WithWorkspaceFiles(w WorkspaceFiles) *Builder {
	if w.Opener == nil || w.Logger == nil {
		return b
	}
	b.wsFiles = &w
	return b
}

// putsFiles is whether a run holds put_file: one with a workspace, where
// files can be read from the store, or a replay, which holds a stand-in.
func (b *Builder) putsFiles(work bool) bool {
	return work && (b.replay || b.wsFiles != nil)
}

// putFile is the tool: a file the conversation holds, read from the store
// and written into the run's workspace, so its programs can work on the
// bytes rather than the model looking at them.
type putFile struct {
	store   AttachmentStore
	open    FileOpener
	logger  *slog.Logger
	ws      *runWorkspace
	session uuid.UUID
	team    uuid.UUID
	timeout time.Duration // keepTimeout when zero; shorter in a test
	put     atomic.Int64
}

func (p *putFile) tool() agent.Tool {
	return agent.Tool{
		Name: PutFileToolName,
		Description: fmt.Sprintf("Put a file of this conversation (one the person sent, or one a tool returned), "+
			"by the id %s gives, into the workspace, so Bash and the other workspace tools can work on its bytes: "+
			"read_attachment only shows it to you. path is where it goes, from %s; left out, it is the file's name. "+
			"A file already there is replaced. Up to %d MiB a file; a run puts at most %d, and a try that fails counts.",
			AttachmentsToolName, workroom.Dir, roomfile.Max>>20, putPerRun),
		Schema: json.RawMessage(`{"type":"object","properties":{` +
			`"id":{"type":"string","description":"the file's id"},` +
			`"path":{"type":"string","description":"where to put it in the workspace; the file's name if left out"}},` +
			`"required":["id"],"additionalProperties":false}`),
		Invoke: p.invoke,
	}
}

// standIn is a replay's put_file: the workspace has moved on since, so a
// call is refused rather than made.
func (p *putFile) standIn(context.Context, json.RawMessage) (string, error) {
	return "", errors.New("this replay holds no workspace, so no file is put")
}

func (p *putFile) invoke(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct {
		ID   string `json:"id"`
		Path string `json:"path"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return "", fmt.Errorf("the arguments are not what %s takes, an id and a path, both strings: %w", PutFileToolName, err)
	}
	id, err := uuid.Parse(strings.TrimSpace(a.ID))
	if err != nil {
		return "", fmt.Errorf("%q is not a file's id; %s lists them", a.ID, AttachmentsToolName)
	}
	if len(a.Path) > maxPath {
		return "", fmt.Errorf("the path is %d bytes; no file's is", len(a.Path))
	}
	row, err := p.store.GetAttachmentInSession(ctx, db.GetAttachmentInSessionParams{ID: id, SessionID: p.session})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("there is no file %s in this conversation; %s lists them", id, AttachmentsToolName)
	}
	if err != nil {
		p.logger.ErrorContext(ctx, "put_file: a file could not be looked up", "file", id, "err", err)
		return "", fmt.Errorf("file %s could not be looked up; nothing was put", id)
	}
	if row.SizeBytes < 0 {
		p.logger.ErrorContext(ctx, "put_file: a file's recorded size is negative", "file", id, "size", row.SizeBytes)
		return "", fmt.Errorf("%s has no size recorded that a file can have; nothing was put", row.Filename)
	}
	if row.SizeBytes > roomfile.Max {
		return "", fmt.Errorf("%s is %s; a file is put up to %s, so it was not put",
			row.Filename, sizeIn(row.SizeBytes, roomfile.Max), sizeIn(roomfile.Max, roomfile.Max))
	}
	// Counted once the file is found, so a wrong id costs nothing; a put that
	// then fails still does, so a room that is down is not asked a
	// twenty-first time.
	if p.put.Add(1) > putPerRun {
		return "", fmt.Errorf("this run has tried to put %d files, the most one run puts", putPerRun)
	}
	to := strings.TrimSpace(a.Path)
	if to == "" {
		to = nameOf(row.Filename)
	}

	timeout := cmp.Or(p.timeout, keepTimeout)
	putting, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	opened, err := p.open.Open(putting, p.team, row.ObjectKey)
	if err != nil {
		// The store's error can name its bucket and key: not the model's.
		p.logger.ErrorContext(ctx, "put_file: a file could not be opened", "file", id, "err", err)
		return "", fmt.Errorf("%s could not be read from where the conversation's files are kept; nothing was put", row.Filename)
	}
	// Watched as it is sent: a store that fails partway, or a file that is
	// not the size its row says, is told as that, not as the room's
	// transport error, which would carry the store's words.
	body := &watched{r: opened, size: row.SizeBytes}
	defer body.Close()

	var placed roomfile.Placed
	_, err = p.ws.call(putting, func(c *workroom.Client) (string, error) {
		var err error
		placed, err = c.Put(putting, to, body, row.SizeBytes)
		return "", err
	})
	var prob *roomfile.Problem
	switch {
	case err == nil:
	case ctx.Err() == nil && errors.Is(putting.Err(), context.DeadlineExceeded):
		return "", fmt.Errorf("%s was still being put after %s, the most a file is given; nothing was put", row.Filename, timeout)
	case ctx.Err() != nil:
		return "", fmt.Errorf("%s was not put: the run stopped: %w", row.Filename, ctx.Err())
	}
	// Read once the request is done, and before its outcome: a body that
	// failed never reached the room whole, so whatever the room answered,
	// nothing was put. The room can answer before the transport has read
	// the body to its end; a failure found after that is not seen here, and
	// the room's answer is told.
	sent, failed := body.result()
	switch {
	case errors.Is(failed, errNotRecordedSize):
		p.logger.ErrorContext(ctx, "put_file: a file is not the size recorded", "file", id, "sent", sent, "recorded", row.SizeBytes)
		return "", fmt.Errorf("%s is not the size recorded for it; nothing was put", row.Filename)
	case failed != nil:
		p.logger.ErrorContext(ctx, "put_file: a file could not be read whole", "file", id, "err", failed)
		return "", fmt.Errorf("%s could not be read whole from where the conversation's files are kept; nothing was put", row.Filename)
	case err == nil:
	case errors.As(err, &prob):
		return "", errors.New(prob.Msg)
	case errors.Is(err, roomfile.ErrOld):
		return "", errors.New("the workspace runs a room image from before put_file, which takes no files. " +
			"A team's own room image has to be rebuilt on the current base image; until then, the file cannot be put")
	case errors.Is(err, sandbox.ErrReplaced):
		return "", errors.New("the workspace was replaced by a fresh one; call again to put the file in it")
	default:
		return "", err
	}
	return fmt.Sprintf("Put %s (%s, %s) at %s.", row.Filename, row.MediaType, sizeOf(placed.Size), placed.Path), nil
}

// putFileFor is put_file, for a run putsFiles says holds it.
func (b *Builder) putFileFor(run db.Run, ws *runWorkspace, work bool) (agent.Tool, bool) {
	if !b.putsFiles(work) {
		return agent.Tool{}, false
	}
	if b.replay {
		p := &putFile{}
		t := p.tool()
		t.Invoke = p.standIn
		return t, true
	}
	p := &putFile{store: b.store, open: b.wsFiles.Opener, logger: b.wsFiles.Logger, ws: ws, session: run.SessionID, team: run.TeamID}
	return p.tool(), true
}

// errNotRecordedSize is a stored file longer or shorter than its row says.
var errNotRecordedSize = errors.New("the file is not the size recorded")

// maxEmptyReads is how many reads in a row may return nothing before a
// store is taken to have stopped: io.ErrNoProgress.
const maxEmptyReads = 100

// watched is a stored file as it is sent: how much went, and why it stopped
// short, if it did: the store's own failure, or a file that is not the size
// its row says. It hands out the recorded size at most, and before the last
// of it leaves, reads one byte further: a file that goes on fails there, so
// the body ends short of its Content-Length and the room keeps nothing.
// Left to the transport, the extra bytes are found only after the recorded
// ones have gone, and a room that answered first has kept the file cut.
// A read that fails hands out nothing, whatever it read: bytes given with an
// error are still written, and the last of them would complete the body.
// Closed once, whoever closes it first: the request's transport, or
// put_file, which can close it while the transport is still reading. The
// store's readers take that: a Close ends a Read under way, as an HTTP
// body's and a file's do, and the decrypting reader's Close only closes
// them.
type watched struct {
	r    io.ReadCloser
	size int64
	once sync.Once

	// mu holds sent and done: the transport reads the body on its own
	// goroutine, which can still be running when the room has answered.
	mu   sync.Mutex
	sent int64 // bytes handed out
	done error // io.EOF once read whole at exactly its size, else why it stopped
}

func (w *watched) Read(b []byte) (int, error) {
	w.mu.Lock()
	sent, done := w.sent, w.done
	w.mu.Unlock()
	if done != nil {
		return 0, done
	}
	if len(b) == 0 {
		return 0, nil
	}
	// left is 0 only on the first read of an empty record: a read that
	// hands out the last bytes ends the body.
	left := w.size - sent
	if int64(len(b)) > left {
		b = b[:left]
	}
	n, err := 0, error(nil)
	if left > 0 {
		n, err = w.read(b)
	}
	switch {
	case err == nil && int64(n) == left:
		// The last recorded bytes, or none: the file must end here, and is
		// checked before they leave.
		err = w.peekPastSize()
	case errors.Is(err, io.EOF) && int64(n) < left:
		err = errNotRecordedSize
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return 0, w.settle(0, err)
	}
	return n, w.settle(n, err)
}

// read is one read of the store's that returns something: bytes, or an
// error, after maxEmptyReads empty ones io.ErrNoProgress.
func (w *watched) read(b []byte) (int, error) {
	for range maxEmptyReads {
		if n, err := w.r.Read(b); n > 0 || err != nil {
			return n, err
		}
	}
	return 0, io.ErrNoProgress
}

// peekPastSize reads one byte beyond the recorded size: io.EOF for a file
// that ends there, errNotRecordedSize for one that goes on, or the store's
// failure.
func (w *watched) peekPastSize() error {
	var one [1]byte
	n, err := w.read(one[:])
	if n > 0 {
		return errNotRecordedSize
	}
	return err
}

// settle counts n bytes handed out and records how the body ended, if it
// did.
func (w *watched) settle(n int, err error) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.sent += int64(n)
	if err != nil {
		// A cancel or a deadline lands here too; put_file tells those as
		// the call's before it reads this.
		w.done = err
	}
	return err
}

// result is how many bytes were handed out, and why the body stopped short,
// if it did.
func (w *watched) result() (int64, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if errors.Is(w.done, io.EOF) {
		return w.sent, nil
	}
	return w.sent, w.done
}

func (w *watched) Close() error {
	var err error
	w.once.Do(func() { err = w.r.Close() })
	return err
}

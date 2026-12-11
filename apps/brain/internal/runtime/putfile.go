package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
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

// WithWorkspaceFiles lets a run with a workspace put a file of its
// conversation in it, read through o. Without it, no run does.
func (b *Builder) WithWorkspaceFiles(o FileOpener) *Builder {
	b.opener = o
	return b
}

// putFile is the tool: a file the conversation holds, read from the store
// and written into the run's workspace, so its programs can work on the
// bytes rather than the model looking at them.
type putFile struct {
	store   AttachmentStore
	open    FileOpener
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
		return "", fmt.Errorf("reading file %s: %w", id, err)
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
	body, err := p.open.Open(putting, p.team, row.ObjectKey)
	if err != nil {
		// The store's error can name its bucket and key: not the model's.
		return "", fmt.Errorf("%s could not be read from where the conversation's files are kept; nothing was put", row.Filename)
	}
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
	case errors.As(err, &prob):
		return "", errors.New(prob.Msg)
	case errors.Is(err, roomfile.ErrOld):
		return "", errors.New("the workspace runs a room image from before put_file, which takes no files. " +
			"A team's own room image has to be rebuilt on the current base image; until then, the file cannot be put")
	case errors.Is(err, sandbox.ErrReplaced):
		return "", errors.New("the workspace was replaced by a fresh one; call again to put the file in it")
	case ctx.Err() == nil && errors.Is(putting.Err(), context.DeadlineExceeded):
		return "", fmt.Errorf("%s was still being put after %s, the most a file is given; it may be cut short, so put it again", row.Filename, timeout)
	default:
		return "", err
	}
	return fmt.Sprintf("Put %s (%s, %s) at %s.", row.Filename, row.MediaType, sizeOf(placed.Size), placed.Path), nil
}

// putFileFor is put_file, for a run with a workspace where files can be read
// from the store. A replay holds a stand-in, as its workspace has moved on.
func (b *Builder) putFileFor(run db.Run, ws *runWorkspace, work bool) (agent.Tool, bool) {
	switch {
	case !work:
		return agent.Tool{}, false
	case b.replay:
		return (&putFile{}).tool(), true
	case ws == nil || b.opener == nil:
		return agent.Tool{}, false
	}
	p := &putFile{store: b.store, open: b.opener, ws: ws, session: run.SessionID, team: run.TeamID}
	return p.tool(), true
}

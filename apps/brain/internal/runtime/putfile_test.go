package runtime

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/iotest"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/approval"
	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox/roomfile"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// opener is the attachment store as put_file reads it: each file's bytes by
// its key, and what was opened.
type opener struct {
	mu   sync.Mutex
	data map[string]string
	err  error
	// readErr fails the file's read after its first readErrAt bytes, 2
	// unless set, or all of them if fewer.
	readErr   error
	readErrAt int
	// onOpen is called as the file is opened, if set.
	onOpen func()
	opened []string
}

func (o *opener) Open(_ context.Context, team uuid.UUID, key string) (io.ReadCloser, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.opened = append(o.opened, team.String()+"/"+key)
	if o.err != nil {
		return nil, o.err
	}
	if o.onOpen != nil {
		o.onOpen()
	}
	if o.readErr != nil {
		at := min(cmp.Or(o.readErrAt, 2), len(o.data[key]))
		return io.NopCloser(io.MultiReader(strings.NewReader(o.data[key][:at]), errReader{o.readErr})), nil
	}
	return io.NopCloser(strings.NewReader(o.data[key])), nil
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

// putFixture is a run with a workspace, in a conversation holding a logo
// the person sent, whose bytes the store holds.
type putFixture struct {
	*fixture
	ws   *fakeWorkspaces
	file db.Attachment
	open *opener
	log  bytes.Buffer
}

const logoBytes = "\x89PNG\r\n\x1a\n\x00\xff"

func newPutFixture(t *testing.T, work bool) *putFixture {
	t.Helper()
	f, ws := newWorkspaceFixture(t, work)
	f.run.SessionID = uuid.New()
	file := attachedFile(f.run.SessionID, "logo-wordmark.png", "image/png", int64(len(logoBytes)))
	f.store.attached = []db.Attachment{file}
	p := &putFixture{fixture: f, ws: ws, file: file, open: &opener{data: map[string]string{file.ObjectKey: logoBytes}}}
	f.builder.WithWorkspaceFiles(WorkspaceFiles{Opener: p.open, Logger: slog.New(slog.NewTextHandler(&p.log, nil))})
	ws.room.answer("/file", http.StatusOK, `{"path":"/workspace/logo-wordmark.png","size":10}`)
	return p
}

func (p *putFixture) put(t *testing.T, args string) (string, error) {
	t.Helper()
	return invoke(t, p.build(t), PutFileToolName, args)
}

func (p *putFixture) args() string { return `{"id":"` + p.file.ID.String() + `"}` }

// The file the person sent arrives in the workspace as its bytes, under its
// own name unless a path is given, read from the store under the run's team.
func TestAPersonsFileIsPutInTheWorkspaceAsItsBytes(t *testing.T) {
	p := newPutFixture(t, true)
	got, err := p.put(t, p.args())
	if err != nil {
		t.Fatal(err)
	}
	if got != "Put logo-wordmark.png (image/png, 10 bytes) at /workspace/logo-wordmark.png." {
		t.Errorf("answer %q", got)
	}
	raw := p.ws.room.raw
	if len(raw) != 1 || raw[0].method != http.MethodPut || raw[0].path != "/file" ||
		raw[0].query != "path=logo-wordmark.png" || string(raw[0].body) != logoBytes {
		t.Fatalf("room was sent %+v", raw)
	}
	if want := p.run.TeamID.String() + "/" + p.file.ObjectKey; len(p.open.opened) != 1 || p.open.opened[0] != want {
		t.Errorf("opened %v, want %s", p.open.opened, want)
	}

	p = newPutFixture(t, true)
	if _, err := p.put(t, `{"id":"`+p.file.ID.String()+`","path":"in/logo.png"}`); err != nil {
		t.Fatal(err)
	}
	if q := p.ws.room.raw[0].query; q != "path=in%2Flogo.png" {
		t.Errorf("query %q", q)
	}
}

// put_file is given only with a workspace and a store to read from, beside
// the attachment tools that name the files; a replay holds a stand-in. It
// writes only the session's own room, so it is judged as Write is.
func TestPutFileIsGivenWithAWorkspace(t *testing.T) {
	if b := newPutFixture(t, true).build(t); !held(b, PutFileToolName) || !held(b, AttachmentsToolName) {
		t.Errorf("with a workspace: put_file %v, attachments %v", held(b, PutFileToolName), held(b, AttachmentsToolName))
	}
	if held(newPutFixture(t, false).build(t), PutFileToolName) {
		t.Error("put_file given without a workspace")
	}
	// With no file yet, the attachment tools still come with it: the
	// tool list is fixed for the run, and a file may be the next message's.
	p := newPutFixture(t, true)
	p.store.attached = nil
	if b := p.build(t); !held(b, AttachmentsToolName) {
		t.Error("put_file given without the tools that name its files")
	}
	// A part missing gives nothing: a nil logger would fail the first call.
	p = newPutFixture(t, true)
	p.builder.wsFiles = nil
	p.builder.WithWorkspaceFiles(WorkspaceFiles{Opener: p.open})
	if held(p.build(t), PutFileToolName) {
		t.Error("put_file given with no logger")
	}
	p = newPutFixture(t, true)
	p.builder.wsFiles = nil
	if held(p.build(t), PutFileToolName) {
		t.Error("put_file given with no store to read from")
	}
	if !reserved(PutFileToolName, reservedFor{}) {
		t.Error("an MCP tool may take put_file's name")
	}
	if got := approval.ClassFor(approval.Room, approval.Actor{}); got != workspaceClass(WriteToolName) {
		t.Errorf("put_file's class %v, Write's %v", got, workspaceClass(WriteToolName))
	}
}

// What cannot be put says why, and nothing reaches the room: a file of
// another conversation, a bad id, one over the limit, a store that fails.
func TestAFileThatCannotBePutSaysWhy(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(p *putFixture) string
		want  string
	}{
		{"not an id", func(*putFixture) string { return `{"id":"logo"}` }, "is not a file's id"},
		{"another conversation's", func(*putFixture) string { return `{"id":"` + uuid.NewString() + `"}` }, "no file"},
		{"too large", func(p *putFixture) string {
			p.store.attached[0].SizeBytes = roomfile.Max + 1
			return p.args()
		}, "a file is put up to 100 MiB"},
		{"store fails", func(p *putFixture) string {
			p.open.err = errors.New("s3: bucket oa-prod key teams/x")
			return p.args()
		}, "could not be read from where the conversation's files are kept"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPutFixture(t, true)
			_, err := p.put(t, tc.setup(p))
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "bucket") {
				t.Fatalf("err %v, want %q", err, tc.want)
			}
			if n := p.ws.room.calls("/file"); n != 0 {
				t.Errorf("room called %d times", n)
			}
		})
	}
}

// The room's answer decides what the model hears: its own refusal as it
// said it, and an image older than the route as one to rebuild.
func TestTheRoomsRefusalIsTold(t *testing.T) {
	p := newPutFixture(t, true)
	p.ws.room.replies["/file"] = reply{status: http.StatusUnprocessableEntity, body: "/workspace/in is a directory; name the file to write\n", problem: true}
	if _, err := p.put(t, p.args()); err == nil || err.Error() != "/workspace/in is a directory; name the file to write" {
		t.Errorf("err %v", err)
	}

	p = newPutFixture(t, true)
	p.ws.room.answer("/file", http.StatusMethodNotAllowed, "GET only")
	if _, err := p.put(t, p.args()); err == nil || !strings.Contains(err.Error(), "room image from before put_file") {
		t.Errorf("err %v", err)
	}
}

// A run puts twenty files at most, a failed try counted.
func TestARunPutsTwentyFilesAtMost(t *testing.T) {
	p := newPutFixture(t, true)
	b := p.build(t)
	tl := tool(t, b, PutFileToolName)
	p.ws.room.answer("/file", http.StatusInternalServerError, "disk full")
	for i := range putPerRun {
		if _, err := tl.Invoke(t.Context(), []byte(p.args())); err == nil {
			t.Fatalf("try %d succeeded against a failing room", i+1)
		}
	}
	_, err := tl.Invoke(t.Context(), []byte(p.args()))
	if err == nil || !strings.Contains(err.Error(), "the most one run puts") {
		t.Errorf("21st: %v", err)
	}
	if n := p.ws.room.calls("/file"); n != putPerRun {
		t.Errorf("room called %d times, want %d", n, putPerRun)
	}
}

// What fails on the brain's side reaches the model in plain words and the
// log in full: a lookup that fails, a store that breaks partway, a stored
// file that is not the size its row says. Nothing put is said to be.
func TestABrainSideFailureIsToldPlainlyAndLogged(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(p *putFixture)
		want  string
		log   string
		// reachesRoom is a failure found once the room was asked; one found
		// before sends the room nothing.
		reachesRoom bool
	}{
		{
			"lookup fails", func(p *putFixture) { p.store.attachedErr = errors.New("pq: conn 10.0.0.5 reset") },
			"could not be looked up; nothing was put", "conn 10.0.0.5 reset", false,
		},
		{
			"store breaks partway", func(p *putFixture) { p.open.readErr = errors.New("s3: bucket oa-prod gone") },
			"could not be read whole", "bucket oa-prod gone", true,
		},
		{
			"shorter than recorded", func(p *putFixture) { p.store.attached[0].SizeBytes = int64(len(logoBytes)) + 5 },
			"is not the size recorded for it", "not the size recorded", true,
		},
		{
			"store breaks at its last byte", func(p *putFixture) {
				p.open.readErr, p.open.readErrAt = errors.New("s3: bucket oa-prod gone"), len(logoBytes)
			},
			"could not be read whole", "bucket oa-prod gone", true,
		},
		{
			"longer than recorded", func(p *putFixture) { p.store.attached[0].SizeBytes = 3 },
			"is not the size recorded for it", "not the size recorded", true,
		},
		{
			"negative size recorded", func(p *putFixture) { p.store.attached[0].SizeBytes = -1 },
			"has a negative size recorded for it", "recorded size is negative", false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPutFixture(t, true)
			tc.setup(p)
			_, err := p.put(t, p.args())
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "10.0.0.5") || strings.Contains(err.Error(), "bucket") {
				t.Fatalf("err %v, want %q and nothing of the cause", err, tc.want)
			}
			if !strings.Contains(p.log.String(), tc.log) {
				t.Errorf("log %q, want %q", p.log.String(), tc.log)
			}
			// Whatever the room was sent was cut short of the size it was
			// told: never a whole body it could keep. The room records a
			// body once its read ends, which can be after put_file returns;
			// a transport that gave up before sending sent it nothing.
			size := p.store.attached[0].SizeBytes
			bodies := p.ws.room.bodiesOnceDone("/file")
			if !tc.reachesRoom && len(bodies) > 0 {
				t.Errorf("the room was sent %d bodies, want none", len(bodies))
			}
			for _, body := range bodies {
				if len(bodies) > 1 || int64(len(body)) >= size {
					t.Errorf("the room got %d bodies, one %d bytes of %d: want at most one, cut short", len(bodies), len(body), size)
				}
			}
		})
	}
}

// A file's own name cannot lead put_file out of where it puts it: the name
// is its last element, cleaned, as keep_file names a file.
func TestAFilesNameIsItsLastElement(t *testing.T) {
	for name, want := range map[string]string{
		"../../etc/passwd": "path=passwd",
		"/etc/x":           "path=x",
		"..":               "path=file",
	} {
		t.Run(name, func(t *testing.T) {
			p := newPutFixture(t, true)
			p.store.attached[0].Filename = name
			if _, err := p.put(t, p.args()); err != nil {
				t.Fatal(err)
			}
			if q := p.ws.room.raw[0].query; q != want {
				t.Errorf("query %q, want %q", q, want)
			}
		})
	}
}

// A replay holds put_file as a stand-in that refuses, as its workspace has
// moved on; so does keep_file's.
func TestAReplaysStandInsRefuse(t *testing.T) {
	p := newPutFixture(t, true)
	p.builder.replay = true
	if _, err := invoke(t, p.build(t), PutFileToolName, p.args()); err == nil || !strings.Contains(err.Error(), "replay holds no workspace") {
		t.Errorf("put_file stand-in: %v", err)
	}
	k := newKeepFixture(t, true).withRoomFiles()
	k.builder.replay = true
	if _, err := invoke(t, k.build(t), KeepFileToolName, `{"path":"a.png"}`); err == nil || !strings.Contains(err.Error(), "replay holds no room") {
		t.Errorf("keep_file stand-in: %v", err)
	}
}

// A run stopped, or a put that runs past its time, is told as that: not as
// the store failing, and nothing is logged as the store's.
func TestAStoppedPutIsNotTheStoresFailure(t *testing.T) {
	p := newPutFixture(t, true)
	ctx, cancel := context.WithCancel(t.Context())
	p.open.readErr = context.Canceled
	p.open.onOpen = cancel
	_, err := tool(t, p.build(t), PutFileToolName).Invoke(ctx, []byte(p.args()))
	if err == nil || !strings.Contains(err.Error(), "the run stopped") || strings.Contains(err.Error(), "could not be read whole") {
		t.Errorf("err %v", err)
	}
	if strings.Contains(p.log.String(), "could not be read whole") {
		t.Errorf("logged as the store's: %s", p.log.String())
	}
}

// The reader hands out a stored file up to its recorded size, and finds one
// that goes on, or a store that fails, before the last of it leaves: the
// body then ends short of its Content-Length, and the room keeps nothing.
// One of exactly its size reads to its end; one that ends early is short;
// whether the store reads at once, a byte at a time, or gives its end with
// its last bytes.
func TestTheBodyWithholdsItsLastReadUntilTheFileHasEnded(t *testing.T) {
	t.Parallel()
	errBoom := errors.New("boom")
	for _, c := range []struct {
		name   string
		data   string
		size   int64
		after  error // the store's error once data is spent, instead of io.EOF
		failed error
	}{
		{"its size", "abcd", 4, nil, nil},
		{"empty", "", 0, nil, nil},
		{"longer", "abcde", 4, nil, errNotRecordedSize},
		{"longer, empty recorded", "a", 0, nil, errNotRecordedSize},
		{"shorter", "abc", 4, nil, errNotRecordedSize},
		{"store fails right after its size", "abcd", 4, errBoom, errBoom},
		{"store fails before its size", "ab", 4, errBoom, errBoom},
		{"store stalls right after its size", "abcd", 4, errStall, io.ErrNoProgress},
		{"store stalls before its size", "ab", 4, errStall, io.ErrNoProgress},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			for mode, wrap := range map[string]func(io.Reader) io.Reader{
				"at once":               func(r io.Reader) io.Reader { return r },
				"a byte at a time":      iotest.OneByteReader,
				"its end with its last": iotest.DataErrReader,
			} {
				t.Run(mode, func(t *testing.T) {
					if errors.Is(c.after, errStall) && mode == "its end with its last" {
						t.Skip("DataErrReader reads on until it gets something, so a stalled store never returns")
					}
					var r io.Reader = strings.NewReader(c.data)
					switch {
					case errors.Is(c.after, errStall):
						r = io.MultiReader(r, stalled{})
					case c.after != nil:
						r = io.MultiReader(r, iotest.ErrReader(c.after))
					}
					w := &watched{r: io.NopCloser(wrap(r)), size: c.size}
					got, err := io.ReadAll(w)
					_, failed := w.result()
					if !errors.Is(failed, c.failed) || !errors.Is(err, c.failed) {
						t.Errorf("failed %v, read error %v; want %v", failed, err, c.failed)
					}
					switch {
					case c.failed == nil && string(got) != c.data:
						t.Errorf("handed out %q, want %q", got, c.data)
					case c.failed != nil && (!strings.HasPrefix(c.data, string(got)) || int64(len(got)) >= max(c.size, 1)):
						// Never the whole recorded size: the body ends short.
						t.Errorf("handed out %q of %q, size %d: want a part short of it", got, c.data, c.size)
					}
				})
			}
		})
	}
}

// errStall marks a store that stops giving anything, without an error.
var errStall = errors.New("stalls")

// stalled is a store that returns nothing and no error, for ever.
type stalled struct{}

func (stalled) Read([]byte) (int, error) { return 0, nil }

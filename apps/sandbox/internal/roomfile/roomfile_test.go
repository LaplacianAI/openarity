package roomfile

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func get(t *testing.T, root, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/file?path="+url.QueryEscape(path), nil)
	Serve(w, r, root, quiet)
	return w
}

// A file is handed over whole, with its length, from a path relative to the
// room's root or absolute.
func TestAFileIsHandedOverWhole(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "mail"), 0o750); err != nil {
		t.Fatal(err)
	}
	want := "%PDF-1.7\n"
	if err := os.WriteFile(filepath.Join(root, "mail", "invoice.pdf"), []byte(want), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"mail/invoice.pdf", filepath.Join(root, "mail", "invoice.pdf")} {
		w := get(t, root, path)
		if w.Code != http.StatusOK || w.Body.String() != want {
			t.Fatalf("%s: %d %q", path, w.Code, w.Body.String())
		}
		if w.Header().Get("Content-Length") != strconv.Itoa(len(want)) || w.Header().Get("Content-Type") != "application/octet-stream" {
			t.Errorf("%s: headers %v", path, w.Header())
		}
	}
}

// What cannot be handed over says why, by the status that fits: missing is
// 404, too large 413 with its size, anything else 422.
func TestAFileThatCannotBeHandedOverSaysWhy(t *testing.T) {
	root := t.TempDir()
	f, err := os.Create(filepath.Join(root, "big.zip"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(MaxDownload + 1); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	exact, err := os.Create(filepath.Join(root, "exact.zip"))
	if err != nil {
		t.Fatal(err)
	}
	if err := exact.Truncate(MaxDownload); err != nil {
		t.Fatal(err)
	}
	_ = exact.Close()
	if err := syscall.Mkfifo(filepath.Join(root, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		path   string
		status int
	}{
		"missing":          {"nothing.pdf", http.StatusNotFound},
		"too large":        {"big.zip", http.StatusRequestEntityTooLarge},
		"exactly the most": {"exact.zip", http.StatusOK},
		"a directory":      {".", http.StatusUnprocessableEntity},
		"a fifo":           {"pipe", http.StatusUnprocessableEntity},
		"no path":          {"", http.StatusUnprocessableEntity},
		"under /proc":      {"/proc/self/environ", http.StatusUnprocessableEntity},
		"/proc by ..":      {root + "/../../../../../../../../proc/self/environ", http.StatusUnprocessableEntity},
	} {
		t.Run(name, func(t *testing.T) {
			w := get(t, root, c.path)
			if w.Code != c.status {
				t.Fatalf("%d %q, want %d", w.Code, w.Body.String(), c.status)
			}
			if refused := w.Header().Get(ProblemHeader) == "1"; refused != (c.status != http.StatusOK) {
				t.Errorf("marked as the room's own refusal: %v", refused)
			}
		})
	}
	if w := get(t, root, "big.zip"); !strings.Contains(w.Body.String(), strconv.Itoa(MaxDownload+1)) {
		t.Errorf("a file too large does not say its size: %q", w.Body.String())
	}
}

// A link is followed to what it names, and the rules hold there: a link into
// /proc is refused as /proc is.
func TestALinkIsJudgedByWhatItNames(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "real.txt"), []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "real.txt"), filepath.Join(root, "alias.txt")); err != nil {
		t.Fatal(err)
	}
	if w := get(t, root, "alias.txt"); w.Code != http.StatusOK || w.Body.String() != "hi" {
		t.Errorf("a link: %d %q", w.Code, w.Body.String())
	}
	if _, err := os.Stat("/proc/self/environ"); err != nil {
		t.Skip("no /proc here")
	}
	if err := os.Symlink("/proc/self/environ", filepath.Join(root, "env")); err != nil {
		t.Fatal(err)
	}
	if w := get(t, root, "env"); w.Code == http.StatusOK {
		t.Errorf("a link into /proc was handed over: %q", w.Body.String())
	}
}

// Only GET: nothing else is a download.
func TestOnlyAGetIsADownload(t *testing.T) {
	w := httptest.NewRecorder()
	Serve(w, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/file?path=x", nil), t.TempDir(), quiet)
	if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET" {
		t.Errorf("%d, Allow %q", w.Code, w.Header().Get("Allow"))
	}
}

func put(t *testing.T, root, path string, body io.Reader, length int64) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/file?path="+url.QueryEscape(path), body)
	r.ContentLength = length
	Receive(w, r, root, quiet)
	return w
}

// A file put is written whole at its path, relative to the root or absolute,
// its directories made, and the answer says where and how large. Binary
// bytes arrive as sent.
func TestAFileIsReceivedWhole(t *testing.T) {
	root := t.TempDir()
	want := "\x89PNG\r\n\x1a\n\x00\xff"
	w := put(t, root, "in/logo.png", strings.NewReader(want), int64(len(want)))
	if w.Code != http.StatusOK {
		t.Fatalf("%d %q", w.Code, w.Body.String())
	}
	at := filepath.Join(root, "in", "logo.png")
	if got, err := os.ReadFile(at); err != nil || string(got) != want {
		t.Fatalf("wrote %q, %v", got, err)
	}
	if !strings.Contains(w.Body.String(), `"path":"`+at+`"`) || !strings.Contains(w.Body.String(), `"size":`+strconv.Itoa(len(want))) {
		t.Errorf("answer %s", w.Body.String())
	}

	// Again, over it, absolute: replaced, keeping its mode.
	if err := os.Chmod(at, 0o600); err != nil {
		t.Fatal(err)
	}
	if w := put(t, root, at, strings.NewReader("v2"), 2); w.Code != http.StatusOK {
		t.Fatalf("%d %q", w.Code, w.Body.String())
	}
	info, _ := os.Stat(at)
	if got, _ := os.ReadFile(at); string(got) != "v2" || info.Mode().Perm() != 0o600 {
		t.Errorf("replaced with %q, mode %v", got, info.Mode().Perm())
	}
}

// What cannot be put says why, as the room's own answer, and leaves nothing
// behind: a directory, /proc, a body said or found to be too large.
func TestAFileThatCannotBeReceivedSaysWhyAndLeavesNothing(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "dir"), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, path string
		body       io.Reader
		length     int64
		status     int
		says       string
	}{
		{"a directory", "dir", strings.NewReader("x"), 1, http.StatusUnprocessableEntity, "is a directory"},
		{"proc", "/proc/self/environ", strings.NewReader("x"), 1, http.StatusUnprocessableEntity, "under /proc"},
		{"no path", "", strings.NewReader("x"), 1, http.StatusUnprocessableEntity, "path is empty"},
		{"said too large", "big.bin", strings.NewReader("x"), MaxUpload + 1, http.StatusRequestEntityTooLarge, "takes a file up to"},
		{"found too large", "big.bin", io.LimitReader(zeros{}, MaxUpload+1), -1, http.StatusRequestEntityTooLarge, "takes a file up to"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := put(t, root, tc.path, tc.body, tc.length)
			if w.Code != tc.status || w.Header().Get(ProblemHeader) != "1" || !strings.Contains(w.Body.String(), tc.says) {
				t.Errorf("%d %q, mark %q", w.Code, w.Body.String(), w.Header().Get(ProblemHeader))
			}
		})
	}
	left, _ := filepath.Glob(filepath.Join(root, "*"))
	if len(left) != 1 {
		t.Errorf("left behind %v", left)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// The workspace takes what the brain sends: 100 MiB, the brain's
// roomfile.Max, which lives in another module and is kept equal by hand.
func TestTheWorkspaceTakesWhatTheBrainSends(t *testing.T) {
	if MaxUpload != 100<<20 {
		t.Errorf("MaxUpload = %d; change the brain's roomfile.Max with it", MaxUpload)
	}
}

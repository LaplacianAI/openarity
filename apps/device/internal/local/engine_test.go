package local

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// A test starts this program again: as the guard of an engine, as an engine, or as
// an app that has one.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "guard":
			os.Exit(Guard(os.Args[2:], os.Stdin))
		case "engine":
			engine(os.Args[2], os.Args[3])
		case "-m": // as llama.cpp's server is started (serves)
			if _, err := os.Stat(os.Args[2]); err != nil || os.Args[3] != "--host" {
				fmt.Println("no such model", os.Args)
				os.Exit(3)
			}
			if strings.HasSuffix(os.Args[len(os.Args)-1], "broken.gguf") { // the part that sees
				engine(os.Args[4], "broken")
			}
			if strings.HasSuffix(os.Args[len(os.Args)-1], "deaf.gguf") {
				engine(os.Args[4], "deaf")
			}
			if strings.HasSuffix(os.Args[len(os.Args)-1], "late.gguf") {
				engine(os.Args[4], "late")
			}
			engine(os.Args[4], "ready")
		case "--model": // as audio.cpp's server is started (reads)
			if !strings.HasPrefix(os.Args[4], "unix:") {
				os.Exit(3)
			}
			engine(strings.TrimPrefix(os.Args[4], "unix:"), "ready")
		case "app":
			e := start(context.Background(), "ready")
			_, err := e.Client(context.Background())
			fmt.Println(e.socket, err)
			select {}
		}
	}
	os.Exit(m.Run())
}

// engine is one that is ready after a moment, never is, or cannot start.
func engine(socket, how string) {
	if how == "broken" {
		fmt.Println("reading the model\nthe model is broken")
		os.Exit(3)
	}
	began := time.Now()
	http.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		if time.Since(began) < 100*time.Millisecond || how == "slow" {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	http.HandleFunc("/inference", func(w http.ResponseWriter, r *http.Request) { // as whisper.cpp's server is asked
		f, head, err := r.FormFile("file")
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		sound := make([]byte, 44)
		_, _ = io.ReadFull(f, sound)
		switch is := r.FormValue; is("language") {
		case "busy":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "half":
			_, _ = io.WriteString(w, `{"segments":[{"te`)
		default:
			text := fmt.Sprintf("in %s at %s and %s as %s over %s, told %s: %d bytes at %d", is("language"), is("temperature"), is("temperature_inc"),
				is("response_format"), is("audio_ctx"), strings.NewReplacer(". ", " + ", ", ", " + ", ".", "").Replace(is("prompt")), head.Size, binary.LittleEndian.Uint32(sound[24:]))
			if strings.Contains(is("prompt"), "Echo") { // it says what it was told, as where nobody talks
				text = is("prompt")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"segments": []map[string]any{{"text": text}}})
		}
	})
	http.HandleFunc("/v1/systemone", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `{"answers":{"q":{"probabilities":{"a":0.9,"b":0.1}}}}`)
	})
	http.HandleFunc("/props", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"chat_template":"{{ '<asr_text>' }}"}`)
	})
	http.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, _ *http.Request) {
		if how == "deaf" || how == "late" && time.Since(began) < 1500*time.Millisecond {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"By llama","reasoning_content":"language English"}}]}`)
	})
	var speaks sync.Mutex
	http.HandleFunc("/v1/audio/speech", func(w http.ResponseWriter, r *http.Request) { // as audio.cpp's server is asked
		var is map[string]string
		if json.NewDecoder(r.Body).Decode(&is) != nil || is["model"] != "pocket_tts" || is["response_format"] != "pcm" || is["stream_format"] != "audio" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if b, err := os.ReadFile(is["voice_ref"]); err != nil || string(b) != "abc" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		// It makes one at a time, and whoever comes meanwhile waits for long. Not behind "late": who
		// asked for it has left, and this server may hear of that only after it is asked again.
		if is["input"] != "late" {
			if !speaks.TryLock() {
				time.Sleep(2 * time.Second)
				return
			}
			defer speaks.Unlock()
		}
		if _, err := os.Stat(is["voice_ref"] + ".mute"); err == nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		switch is["input"] {
		case "stalls":
			_, _ = io.WriteString(w, "abcd")
			_ = http.NewResponseController(w).Flush()
			select {
			case <-time.After(5 * time.Second):
			case <-r.Context().Done():
			}
		case "broken":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, "what went wrong")
		case "nothing":
		case "late":
			select {
			case <-time.After(2 * time.Second):
			case <-r.Context().Done():
			}
			_, _ = io.WriteString(w, "too late")
		default:
			for _, piece := range []string{"abc", "d", "efgh"} { // a sample may come in two parts
				_, _ = io.WriteString(w, piece)
				_ = http.NewResponseController(w).Flush()
				time.Sleep(20 * time.Millisecond)
			}
			if is["input"] == "half" {
				panic(http.ErrAbortHandler)
			}
		}
	})
	http.HandleFunc("/crash", func(http.ResponseWriter, *http.Request) { os.Exit(1) })
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "unix", socket)
	if err == nil {
		err = http.Serve(l, nil) //nolint:gosec // a test's
	}
	fmt.Println(err)
	os.Exit(1)
}

func start(ctx context.Context, how string) *Engine {
	self, err := os.Executable()
	if err != nil {
		panic(err)
	}
	return Start(ctx, []string{self, "guard"}, []string{self, "engine", Socket, how}, "/health")
}

func client(t *testing.T, e *Engine) *http.Client {
	t.Helper()
	ctx, done := context.WithTimeout(t.Context(), 20*time.Second)
	defer done()
	by, err := e.Client(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return by
}

func gone(t *testing.T, what string, by *http.Client) {
	t.Helper()
	for began := time.Now(); answers(context.Background(), by, "/health"); time.Sleep(20 * time.Millisecond) {
		if time.Since(began) > 10*time.Second {
			t.Fatalf("%s, and the engine is still there", what)
		}
	}
}

// An engine is asked once it is ready. One that stops is started again, somewhere
// else, and whoever asks meanwhile waits. It ends with the app. Nobody but this
// person may go where it is.
func TestAnEngineIsKeptRunning(t *testing.T) {
	t.Parallel()
	ctx, end := context.WithCancel(t.Context())
	defer end()
	e := start(ctx, "ready")
	m := &Model{Engine: e, Name: "small"}
	ask := func() {
		t.Helper()
		in, done := context.WithTimeout(t.Context(), 20*time.Second)
		defer done()
		if got, err := m.Ask(in, understand.Facts{{Name: "heard", Is: "x"}}, understand.Question{Answers: understand.Facts{{Name: "a"}, {Name: "b"}}}); err != nil || got["a"] != .9 {
			t.Fatalf("it says %v, %v", got, err)
		}
	}
	ask()
	first := client(t, e)
	folder := filepath.Dir(e.socket)
	if is, err := os.Stat(folder); err != nil || is.Mode().Perm() != 0o700 {
		t.Errorf("it is in %s, which others may open: %v, %v", folder, is.Mode(), err)
	}
	// crashes has it crash, and next waits until another runs.
	crashes := func(by *http.Client) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://engine/crash", nil)
		if err != nil {
			t.Fatal(err)
		}
		if resp, err := by.Do(req); err == nil {
			_ = resp.Body.Close()
			t.Error("it did not crash")
		}
		gone(t, "it crashed", by)
	}
	next := func(by *http.Client) {
		t.Helper()
		for began := time.Now(); client(t, e) == by; time.Sleep(10 * time.Millisecond) { // until that is noticed
			if time.Since(began) > 10*time.Second {
				t.Fatal("it is taken for one that runs")
			}
		}
		ask()
	}
	crashes(first)
	next(first)
	// It is where the first was, in a folder that was this app's all the time.
	if got := filepath.Dir(e.socket); got != folder {
		t.Errorf("it is in %s now, want it in %s still", got, folder)
	}
	// A system that tidies up may take that. The next one gets another.
	second := client(t, e)
	crashes(second)
	if err := os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}
	next(second)

	last := client(t, e)
	folder = filepath.Dir(e.socket)
	end()
	select {
	case <-e.Over():
	case <-time.After(10 * time.Second):
		t.Fatal("it goes on after its app")
	}
	gone(t, "the app ended", last)
	if _, err := e.Client(t.Context()); err == nil {
		t.Error("it can be asked after its end")
	}
	if _, err := os.Stat(folder); err == nil {
		t.Errorf("%s is left", folder)
	}
	short, stop := context.WithCancel(t.Context())
	brief := &Engine{command: e.command, health: e.health, up: make(chan struct{})}
	go func() { _, _ = brief.Client(t.Context()); time.Sleep(200 * time.Millisecond); stop() }()
	if answered, _ := brief.run(short); answered < 100*time.Millisecond {
		t.Errorf("one that answered for a while did so for %s", answered)
	}
}

// The path of a socket may not be long, and that of the folder for what is temporary is
// what it is.
func TestTheSocketHasRoom(t *testing.T) {
	long := filepath.Join(t.TempDir(), strings.Repeat("long", 20))
	if err := os.Mkdir(long, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", long)
	folder, err := private()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(folder) }()
	if is, err := os.Stat(folder); err != nil || is.Mode().Perm() != 0o700 {
		t.Errorf("others may open %s: %v, %v", folder, is.Mode(), err)
	}
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", filepath.Join(folder, "e.sock"))
	if err != nil {
		t.Fatal(err)
	}
	_ = l.Close()
}

// fell waits until an engine did not start, however busy this computer is.
func fell(t *testing.T, e *Engine) {
	t.Helper()
	for began := time.Now(); time.Since(began) < 20*time.Second; time.Sleep(5 * time.Millisecond) {
		if _, _, why := e.now(); why != nil {
			return
		}
	}
	t.Error("it does not fail")
}

// Whoever asks an engine that cannot start hears why, and one that is not ready yet
// is not asked.
func TestAnEngineThatDoesNotRun(t *testing.T) {
	t.Parallel()
	for how, want := range map[string]string{
		"broken": "its engine does not run: it did not start (exit status 3): the model is broken",
		"slow":   context.DeadlineExceeded.Error(),
	} {
		e := start(t.Context(), how)
		if how == "broken" {
			fell(t, e)
		}
		ctx, done := context.WithTimeout(t.Context(), 300*time.Millisecond)
		defer done()
		if _, err := e.Client(ctx); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%s: %v, want %q", how, err, want)
		}
	}
	// What never answered did not run, however long it took to fail: the next try waits.
	self, _ := os.Executable()
	if answered, err := (&Engine{command: []string{self, "engine", Socket, "broken"}}).run(t.Context()); answered != 0 || err == nil {
		t.Errorf("one that is broken answered for %s, %v", answered, err)
	}
	none := Start(t.Context(), nil, []string{"/no/such/engine"}, "/")
	fell(t, none)
	ctx, done := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer done()
	if _, err := none.Client(ctx); err == nil || !strings.Contains(err.Error(), "no such file") {
		t.Errorf("none at all: %v", err)
	}
}

// An app that is killed can end nothing. Its engine ends all the same, or it would
// hold its memory until the computer is started again.
func TestAnEngineDoesNotOutliveItsApp(t *testing.T) {
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	app := exec.CommandContext(t.Context(), self, "app")
	out, err := app.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	line := make([]byte, 100)
	n, err := out.Read(line)
	if err != nil {
		t.Fatal(err)
	}
	at, _, _ := strings.Cut(string(line[:n]), " ")
	by := through(at)
	if !answers(t.Context(), by, "/health") {
		t.Fatalf("there is no engine at %q", at)
	}
	if err := app.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = app.Wait()
	gone(t, "the app was killed", by)
}

// A guard that is asked to end takes its engine with it.
func TestAGuardEndsItsEngine(t *testing.T) {
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	folder, err := os.MkdirTemp("", "oa")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(folder) }()
	at := filepath.Join(folder, "e.sock")
	guard := exec.CommandContext(t.Context(), self, "guard", self, "engine", at, "ready")
	in, err := guard.StdinPipe() // which stays open
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()
	if err := guard.Start(); err != nil {
		t.Fatal(err)
	}
	by := through(at)
	for began := time.Now(); !answers(t.Context(), by, "/health"); time.Sleep(20 * time.Millisecond) {
		if time.Since(began) > 10*time.Second {
			t.Fatal("it does not start")
		}
	}
	if err := guard.Process.Signal(os.Interrupt); err != nil {
		t.Skip("this system asks no program to end:", err)
	}
	_ = guard.Wait()
	gone(t, "its guard was asked to end", by)
}

func TestAGuardGivesWhatItsProgramDoes(t *testing.T) {
	t.Parallel()
	self, _ := os.Executable()
	forever, keep := io.Pipe()
	defer func() { _ = keep.Close() }()
	for want, command := range map[int][]string{0: {"/usr/bin/true"}, 1: {"/no/such/program"}, 2: nil, 3: {self, "engine", "0", "broken"}} {
		if want == 0 {
			if _, err := os.Stat(command[0]); err != nil {
				continue // as on Windows
			}
		}
		if got := Guard(command, forever); got != want {
			t.Errorf("%q gives %d, want %d", command, got, want)
		}
	}
	if got := Guard([]string{self, "engine", "0", "slow"}, strings.NewReader("")); got == 0 {
		t.Error("one that was ended as its app went gives 0")
	}
}

// Of what an engine prints its last lines are kept, for why it stopped, and no more.
func TestOnlyItsLastWordsAreKept(t *testing.T) {
	t.Parallel()
	l := &lastWords{}
	for i := range 5000 {
		_, _ = fmt.Fprintln(l, "line", i)
	}
	if got := l.String(); got != "line 4998 line 4999" || len(l.b) > 2*wordsMost {
		t.Errorf("%q of %d bytes", got, len(l.b))
	}
}

// Whoever asks waits for an engine that starts as long as for an answer.
func TestAnEngineThatIsNotUpIsGivenUp(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		m, began := &Model{Engine: &Engine{over: make(chan struct{}), up: make(chan struct{})}}, time.Now()
		if _, err := m.Ask(t.Context(), nil, understand.Question{}); err == nil || time.Since(began) != askIn {
			t.Errorf("%v after %s, want none after %s", err, time.Since(began), askIn)
		}
	})
}

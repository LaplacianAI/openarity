package local

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
			engine(os.Args[4], "ready")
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
				is("response_format"), is("audio_ctx"), is("prompt"), head.Size, binary.LittleEndian.Uint32(sound[24:]))
			_ = json.NewEncoder(w).Encode(map[string]any{"segments": []map[string]any{{"text": text}}})
		}
	})
	http.HandleFunc("/v1/systemone", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `{"answers":{"q":{"probabilities":{"a":0.9,"b":0.1}}}}`)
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

// A model elsewhere takes the same request, with its key. What is no answer is an
// error, and never a guess.
func TestAModelIsAsked(t *testing.T) {
	t.Parallel()
	choice := understand.Question{Text: "Which?", Answers: understand.Facts{{Name: "b", Is: "two"}, {Name: "a", Is: "one"}}}
	truth := understand.Question{Text: "Is it?", YesOrNo: true, Answers: understand.Facts{{Name: understand.Yes, Is: "yes"}, {Name: understand.No, Is: "no"}}}
	untold := "the small model does not say how likely"
	for name, c := range map[string]struct {
		q      understand.Question
		status int
		says   string
		want   string
		body   string
	}{
		"a choice":          {choice, 200, `{"answers":{"q":{"choice":"a","probabilities":{"a":0.7,"b":0.3}}}}`, "map[a:0.7 b:0.3]", `{"model":"small","state":{"heard":"x"},"questions":{"q":{"type":"choice","instructions":"Which?","criteria":{"b":"two","a":"one"}}}}`},
		"a yes or a no":     {truth, 200, `{"answers":{"q":{"noul":0.25}}}`, "map[false:0.75 true:0.25]", `{"model":"small","state":{"heard":"x"},"questions":{"q":{"type":"noul","instructions":"Is it?","criteria":{"true":"yes","false":"no"}}}}`},
		"it gives both":     {truth, 200, `{"answers":{"q":{"probabilities":{"true":0.25,"false":0.75}}}}`, "map[false:0.75 true:0.25]", ""},
		"none":              {choice, 200, `{"answers":{}}`, untold, ""},
		"none to that":      {choice, 200, `{"answers":{"other":{"probabilities":{"a":0.7,"b":0.3}}}}`, untold, ""},
		"one is missing":    {choice, 200, `{"answers":{"q":{"probabilities":{"a":1}}}}`, untold, ""},
		"by other names":    {truth, 200, `{"answers":{"q":{"probabilities":{"True":0.99,"False":0.01}}}}`, untold, ""},
		"a choice as one":   {choice, 200, `{"answers":{"q":{"noul":1}}}`, untold, ""},
		"more than certain": {choice, 200, `{"answers":{"q":{"probabilities":{"a":1.5,"b":0.5}}}}`, untold, ""},
		"less than never":   {choice, 200, `{"answers":{"q":{"probabilities":{"a":-0.5,"b":0.5}}}}`, untold, ""},
		"nonsense":          {choice, 200, `<html>`, "the small model's answer makes no sense", ""},
		"it is overwhelmed": {choice, 503, `{"answers":{"q":{"noul":1}}}`, "the small model answered 503 Service Unavailable", ""},
	} {
		var asked string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			asked = r.Method + " " + r.URL.Path + " " + r.Header.Get("Authorization") + " " + string(b)
			w.WriteHeader(c.status)
			_, _ = io.WriteString(w, c.says)
		}))
		m := &Model{Address: srv.URL + "/", Key: "key", Name: "small"}
		got, err := m.Ask(t.Context(), understand.Facts{{Name: "heard", Is: "x"}}, c.q)
		if said := fmt.Sprint(got); err != nil && !strings.HasPrefix(err.Error(), c.want) || err == nil && said != c.want {
			t.Errorf("%s: %s, %v; want %s", name, said, err, c.want)
		}
		if c.body != "" && asked != "POST /v1/systemone Bearer key "+c.body {
			t.Errorf("%s: asked with %s", name, asked)
		}
		srv.Close()
	}
	if _, err := (&Model{Address: "http://127.0.0.1:1"}).Ask(t.Context(), nil, choice); err == nil {
		t.Error("nobody is there, and it answered")
	}
	var _ understand.Model = &Model{}
}

// What they said and what is in front of them goes to whom they chose alone, and to
// nobody on the way.
func TestAModelElsewhereIsAskedInPrivate(t *testing.T) {
	t.Parallel()
	for address, want := range map[string]string{
		"http://models.example.com":     "has to be reached over https",
		"http://127.0.0.1.example.com":  "has to be reached over https",
		"ftp://127.0.0.1":               "has to be reached over https",
		"models.example.com":            "is no address",
		"":                              "is no address",
		"http://localhost:1":            "cannot be reached",
		"http://[::1]:1":                "cannot be reached",
		"https://127.0.0.1:1/some/path": "cannot be reached",
	} {
		if _, err := (&Model{Address: address, Key: "secret"}).Ask(t.Context(), nil, understand.Question{}); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "secret") {
			t.Errorf("%q: %v, want that it %s", address, err, want)
		}
	}
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("somebody else was told") }))
	defer other.Close()
	srv := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer srv.Close()
	if _, err := (&Model{Address: srv.URL}).Ask(t.Context(), nil, understand.Question{}); err == nil || !strings.Contains(err.Error(), "307") {
		t.Errorf("it was led on: %v", err)
	}
}

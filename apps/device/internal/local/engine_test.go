package local

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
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
		case "app":
			fmt.Println(start(context.Background(), "ready").Address(context.Background()))
			select {}
		}
	}
	os.Exit(m.Run())
}

// engine is one that is ready after a moment, never is, or cannot start.
func engine(port, how string) {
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
	http.HandleFunc("/v1/systemone", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `{"answers":{"q":{"probabilities":{"a":0.9,"b":0.1}}}}`)
	})
	http.HandleFunc("/crash", func(http.ResponseWriter, *http.Request) { os.Exit(1) })
	fmt.Println(http.ListenAndServe("127.0.0.1:"+port, nil)) //nolint:gosec // a test's
	os.Exit(1)
}

func start(ctx context.Context, how string) *Engine {
	self, err := os.Executable()
	if err != nil {
		panic(err)
	}
	return Start(ctx, []string{self, "guard"}, []string{self, "engine", Port, how}, "/health")
}

func address(t *testing.T, e *Engine) string {
	t.Helper()
	ctx, done := context.WithTimeout(t.Context(), 20*time.Second)
	defer done()
	at, err := e.Address(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func gone(t *testing.T, what, address string) {
	t.Helper()
	for began := time.Now(); answers(context.Background(), address+"/health"); time.Sleep(20 * time.Millisecond) {
		if time.Since(began) > 10*time.Second {
			t.Fatalf("%s, and the engine is still there", what)
		}
	}
}

// An engine is asked once it is ready. One that stops is started again, somewhere
// else, and whoever asks meanwhile waits. It ends with the app.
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
	first := address(t, e)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, first+"/crash", nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp, err := http.DefaultClient.Do(req); err == nil {
		_ = resp.Body.Close()
		t.Error("it did not crash")
	}
	gone(t, "it crashed", first)
	for began := time.Now(); address(t, e) == first; time.Sleep(10 * time.Millisecond) { // until that is noticed
		if time.Since(began) > 10*time.Second {
			t.Fatal("it is taken for one that runs")
		}
	}
	ask()

	last := address(t, e)
	end()
	select {
	case <-e.Over():
	case <-time.After(10 * time.Second):
		t.Fatal("it goes on after its app")
	}
	gone(t, "the app ended", last)
	if _, err := e.Address(t.Context()); err == nil {
		t.Error("it has an address after its end")
	}
}

// Whoever asks an engine that cannot start hears why, and one that is not ready yet
// is not asked.
func TestAnEngineThatDoesNotRun(t *testing.T) {
	t.Parallel()
	for how, want := range map[string]string{
		"broken": "the small model does not run: it did not start (exit status 3): the model is broken",
		"slow":   context.DeadlineExceeded.Error(),
	} {
		e := start(t.Context(), how)
		ctx, done := context.WithTimeout(t.Context(), 900*time.Millisecond)
		defer done()
		if _, err := e.Address(ctx); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%s: %v, want %q", how, err, want)
		}
	}
	none := Start(t.Context(), nil, []string{"/no/such/engine"}, "/")
	ctx, done := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer done()
	if _, err := none.Address(ctx); err == nil || !strings.Contains(err.Error(), "no such file") {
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
	if !answers(t.Context(), at+"/health") {
		t.Fatalf("there is no engine at %q", at)
	}
	if err := app.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = app.Wait()
	gone(t, "the app was killed", at)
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
	truth := understand.Question{Text: "Is it?", Answers: understand.Facts{{Name: "true", Is: "yes"}, {Name: "false", Is: "no"}}}
	for name, c := range map[string]struct {
		q      understand.Question
		status int
		says   string
		want   string
		body   string
	}{
		"a choice":          {choice, 200, `{"answers":{"q":{"choice":"a","probabilities":{"a":0.7,"b":0.3}}}}`, "map[a:0.7 b:0.3]", `{"model":"small","state":{"heard":"x"},"questions":{"q":{"type":"choice","instructions":"Which?","criteria":{"b":"two","a":"one"}}}}`},
		"a yes or a no":     {truth, 200, `{"answers":{"q":{"noul":0.25}}}`, "map[false:0.75 true:0.25]", `{"model":"small","state":{"heard":"x"},"questions":{"q":{"type":"noul","instructions":"Is it?","criteria":{"true":"yes","false":"no"}}}}`},
		"none":              {choice, 200, `{"answers":{}}`, "the small model did not answer", ""},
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

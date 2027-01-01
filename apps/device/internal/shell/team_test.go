package shell

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// team is a server with a team's agent and one chat, which every stream gives from where
// it was heard, and goes on with as it is written.
type team struct {
	due  []agents.Scheduled // what is to begin here
	dues []agents.Due       // and what it was told of that

	looksFor []agents.Watcher // what this computer looks for

	*httptest.Server
	works func(r *run) // what the agent does with something said

	mu    sync.Mutex
	news  chan struct{} // closed as something changes
	chat  []stream.Envelope
	key   string // the one key that opens anything
	out   string // what a key that opens nothing is told
	away  bool   // it answers nobody
	keeps bool   // it signs nobody out
	// signsOut is what comes before it does, if set.
	signsOut func()
	hears    bool // somebody listens, and misses nothing from here on
	listens  int  // how many streams are open
	said     []agents.Words
	posts    int // how often something was sent to be said
	runs     []*run
	decided  []string
	goesOn   chan struct{} // until it is closed, more may come of what they decided
	cut      bool          // somebody stopped listening to that before
	stopped  []string
	refuses  string // what it does not take
	looks    map[string]chan agents.Answer
}

// run is the agent at work.
type run struct {
	t         *team
	id, asked string
	over      bool
}

func newTeam(t *testing.T, works func(r *run)) *team {
	t.Helper()
	keyring.MockInit()
	s := &team{works: works, news: make(chan struct{}), key: "oad_key", looks: map[string]chan agents.Answer{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /device/claim", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(agents.Linked{ID: "d1", Name: "Dana’s MacBook Air", Team: "Acme", Key: "oad_key"})
	})
	mux.HandleFunc("GET /device", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"id":"d1","name":"Dana’s MacBook Air","person":"Dana","team":{"name":"Acme"},"bots":[{"agent":"Max","word":null}]}`)
	})
	mux.HandleFunc("DELETE /device", func(w http.ResponseWriter, _ *http.Request) {
		if s.signsOut != nil {
			s.signsOut()
		}
		s.change(func() {
			if s.keeps {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			s.key = ""
			w.WriteHeader(http.StatusNoContent)
		})
	})
	mux.HandleFunc("POST /device/say", func(w http.ResponseWriter, r *http.Request) {
		var a agents.Words
		_ = json.NewDecoder(r.Body).Decode(&a)
		s.mu.Lock()
		no := a.Text == s.refuses
		s.mu.Unlock()
		if no {
			http.Error(w, "that is too long", http.StatusRequestEntityTooLarge)
			return
		}
		var is *run
		s.change(func() {
			s.posts++
			if at := slices.IndexFunc(s.said, func(w agents.Words) bool { return w.Key == a.Key }); at >= 0 {
				is = s.runs[at] // said before
				return
			}
			s.said = append(s.said, a)
			is = &run{t: s, id: fmt.Sprintf("r%d", len(s.said)), asked: a.Text}
			s.runs = append(s.runs, is)
			s.put("", stream.Custom{Name: agents.Delivered, Value: []byte(`{"message_id":"` + is.id + `m","to":[{"agent":"Max","bot_id":"b1","run_id":"` + is.id + `"}]}`)})
			s.put(is.id, stream.MessageConsumed{MessageIDs: []string{is.id + "m"}})
			s.put(is.id, stream.RunStarted{Agent: "Max"})
			go func() {
				s.works(is)
				is.ends(stream.RunFinished{Status: stream.StatusSucceeded})
			}()
		})
		s.stream(w, r, is.id, func() bool { return is.over })
	})
	mux.HandleFunc("POST /device/approvals/{id}", func(w http.ResponseWriter, r *http.Request) {
		var a struct {
			Approve bool
			Reason  string
		}
		_ = json.NewDecoder(r.Body).Decode(&a)
		s.change(func() {
			s.decided = append(s.decided, fmt.Sprintf("%s: %v %s", r.PathValue("id"), a.Approve, a.Reason))
			s.put("r1", stream.ApprovalDecided{ApprovalID: r.PathValue("id"), Decision: "approved"})
		})
		s.stream(w, r, "", func() bool {
			select {
			case <-s.goesOn:
				return true
			default:
				return s.goesOn == nil
			}
		})
		s.change(func() { s.cut = s.cut || r.Context().Err() != nil })
	})
	mux.HandleFunc("POST /device/looks/{id}", func(_ http.ResponseWriter, r *http.Request) {
		var a agents.Answer
		if _ = json.NewDecoder(r.Body).Decode(&a); a.Still == "" {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.looks[r.PathValue("id")] <- a
		}
	})
	mux.HandleFunc("POST /device/stop", func(_ http.ResponseWriter, r *http.Request) {
		var a struct {
			RunID  string `json:"run_id"`
			Behind int32  `json:"behind"`
		}
		_ = json.NewDecoder(r.Body).Decode(&a)
		if a.Behind != 0 {
			a.RunID += fmt.Sprint(" ", a.Behind)
		}
		s.change(func() { s.stopped = append(s.stopped, a.RunID) })
	})
	mux.HandleFunc("GET /device/schedules", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"items": append([]agents.Scheduled{}, s.due...)})
	})
	mux.HandleFunc("POST /device/schedules/{id}/due", func(w http.ResponseWriter, r *http.Request) {
		var d agents.Due
		_ = json.NewDecoder(r.Body).Decode(&d)
		is := &run{t: s, id: "due " + r.PathValue("id")}
		s.change(func() {
			s.due, s.dues = nil, append(s.dues, d)
			if d.Skip {
				return
			}
			s.runs = append(s.runs, is)
			s.put(is.id, stream.RunStarted{Agent: "Max"})
			go func() {
				s.works(is)
				is.ends(stream.RunFinished{Status: stream.StatusSucceeded})
			}()
		})
		_ = json.NewEncoder(w).Encode(agents.Begun{Run: is.id, Outcome: "started"})
	})
	mux.HandleFunc("GET /device/watchers", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"items": append([]agents.Watcher{}, s.looksFor...)})
	})
	pauses := func(set func(id string, yes bool) bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var is struct{ Paused bool }
			_ = json.NewDecoder(r.Body).Decode(&is)
			s.mu.Lock()
			defer s.mu.Unlock()
			if !set(r.PathValue("id"), is.Paused) {
				http.Error(w, "no such thing here", http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}
	}
	mux.HandleFunc("PUT /device/watchers/{id}/paused", pauses(func(id string, yes bool) bool {
		i := slices.IndexFunc(s.looksFor, func(w agents.Watcher) bool { return w.ID == id })
		if i >= 0 {
			s.looksFor[i].Paused = yes
		}
		return i >= 0
	}))
	mux.HandleFunc("PUT /device/schedules/{id}/paused", pauses(func(id string, yes bool) bool {
		i := slices.IndexFunc(s.due, func(d agents.Scheduled) bool { return d.ID == id })
		if i >= 0 {
			s.due[i].Paused = yes
		}
		return i >= 0
	}))
	mux.HandleFunc("GET /device/events", func(w http.ResponseWriter, r *http.Request) { s.stream(w, r, "", nil) })
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		away, key, out := s.away, s.key, s.out
		s.mu.Unlock()
		switch {
		case away:
			panic(http.ErrAbortHandler)
		case r.URL.Path != "/device/claim" && r.Header.Get("Authorization") != "Bearer "+key:
			w.Header().Set("WWW-Authenticate", `Bearer realm="openarity device"`)
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, out)
		default:
			mux.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(func() { s.CloseClientConnections(); s.Close() })
	return s
}

func (s *team) change(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
	close(s.news)
	s.news = make(chan struct{})
}

// put adds to the chat, with the lock held.
func (s *team) put(run string, e stream.Event) {
	s.chat = append(s.chat, stream.Envelope{Seq: int64(len(s.chat) + 1), At: time.Now(), RunID: run, Event: e})
}

// stream gives the chat from after what was heard on, until it is over, or for as long as
// someone listens and the key opens it. Who has some words is said on the stream of these alone,
// which is by the run that has them.
func (s *team) stream(w http.ResponseWriter, r *http.Request, by string, over func() bool) {
	after, err := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
	s.mu.Lock()
	if err != nil {
		if after = int64(len(s.chat)); over != nil {
			after = 0
		}
	}
	s.hears = s.hears || over == nil
	s.listens++
	runs := s.atWork(after)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.listens--
		s.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	write := func(env stream.Envelope) {
		kind, data, err := stream.Encode(env)
		if err != nil {
			panic(err)
		}
		_, _ = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", env.Seq, kind, data)
		_ = http.NewResponseController(w).Flush()
	}
	write(stream.Envelope{Seq: after, At: time.Now(), Event: stream.Custom{Name: "at_work", Value: runs}})
	for {
		s.mu.Lock()
		news, more, done, gone := s.news, slices.Clone(s.chat[min(after, int64(len(s.chat))):]), over != nil && over(), s.key == "" || s.away
		s.mu.Unlock()
		if gone {
			return
		}
		for _, env := range more {
			after = env.Seq
			if is, custom := env.Event.(stream.Custom); custom && is.Name == agents.Delivered {
				if id := agents.ReachOf(is).MessageID; id != "" && id != by+"m" {
					continue
				}
			}
			write(env)
		}
		if done {
			write(stream.Envelope{Seq: after, At: time.Now(), Event: stream.Custom{Name: "over"}})
			return
		}
		select {
		case <-news:
		case <-r.Context().Done():
			return
		}
	}
}

// atWork is whose runs go on after an event, which a stream that begins there says first.
func (s *team) atWork(after int64) []byte {
	type goes struct {
		RunID  string `json:"run_id"`
		Agent  string `json:"agent"`
		Parent string `json:"parent_run_id,omitempty"`
	}
	all := struct {
		Runs []goes `json:"runs"`
	}{[]goes{}}
	for _, env := range s.chat[:min(after, int64(len(s.chat)))] {
		switch is := env.Event.(type) {
		case stream.RunStarted:
			all.Runs = append(all.Runs, goes{env.RunID, is.Agent, is.ParentRunID})
		case stream.RunFinished:
			all.Runs = slices.DeleteFunc(all.Runs, func(r goes) bool { return r.RunID == env.RunID })
		}
	}
	b, _ := json.Marshal(all)
	return b
}

func (r *run) put(e stream.Event) { r.t.change(func() { r.t.put(r.id, e) }) }

func (r *run) ends(e stream.RunFinished) {
	r.t.change(func() {
		if !r.over {
			r.t.put(r.id, e)
			r.over = true
		}
	})
}

func (r *run) writes(message, text string) {
	r.put(stream.TextMessageChunk{MessageID: message, Delta: text})
}

// unasked is whether no words of theirs led to it, as the server says with each step.
func (r *run) unasked() *bool {
	is := strings.HasPrefix(r.id, "due ")
	return &is
}

func (r *run) does(lines ...string) {
	for _, line := range lines {
		is, _ := json.Marshal(agents.Asked{DeviceID: "d1", Do: line, Unasked: r.unasked()})
		r.put(stream.Custom{Name: "device", Value: is})
	}
}

// sees is what the computer answers to a look.
func (r *run) sees() agents.Answer { return r.asks(agents.Asked{}) }

// asks is a look that may ask for more than the window.
func (r *run) asks(a agents.Asked) agents.Answer {
	got := make(chan agents.Answer, 1)
	r.t.change(func() {
		id := fmt.Sprintf("look%d", len(r.t.looks))
		r.t.looks[id] = got
		a.DeviceID, a.Look, a.Unasked = "d1", id, r.unasked()
		is, _ := json.Marshal(a)
		r.t.put(r.id, stream.Custom{Name: "device", Value: is})
	})
	select {
	case a := <-got:
		return a
	case <-time.After(10 * time.Second):
		return agents.Answer{Problem: "it never came"}
	}
}

// dana is a computer whose person is signed in, in their browser: they press Link at
// once, where one opens.
type dana struct {
	not     atomic.Bool // allowed by the system
	locked  atomic.Bool
	idle    atomic.Int64 // how long nobody touched it
	blind   bool         // no browser opens
	slow    bool         // they press nothing
	pages   chan string
	allowed atomic.Int32 // how often they were shown where to allow it
}

func (*dana) Name(context.Context) string   { return "Dana’s MacBook Air" }
func (*dana) Platform() string              { return "macos" }
func (*dana) Locale(context.Context) string { return "en_IN" }
func (d *dana) Allowed() bool               { return !d.not.Load() }
func (d *dana) Away() (bool, time.Duration) { return d.locked.Load(), time.Duration(d.idle.Load()) }
func (d *dana) Allow(context.Context) error {
	d.allowed.Add(1)
	return nil
}

func (d *dana) AllowPictures(context.Context) error {
	d.allowed.Add(100)
	return nil
}

func (d *dana) Browse(ctx context.Context, address string) error {
	if d.pages != nil {
		d.pages <- address
	}
	if d.blind {
		return errors.New("no browser")
	}
	if !d.slow {
		go presses(context.WithoutCancel(ctx), address)
	}
	return nil
}

// presses is Link, on the page where they are asked.
func presses(ctx context.Context, address string) {
	u, _ := url.Parse(address)
	q := u.Query()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+q.Get("port")+"/linked?pass=oap_x&state="+q.Get("state"), nil)
	if resp, err := http.DefaultClient.Do(req); err == nil {
		_ = resp.Body.Close()
	}
}

// app is a shell, and what it shows.
type app struct {
	*Shell
	t    *testing.T
	mail *pretend.Mail
	on   *pretend.Computer

	seen sync.Mutex
	now  Shows
	all  []Shows
	news chan struct{}
}

// starts runs an app on a computer with a mail in front, linked to a team where there is
// one. change changes how it is made.
func starts(t *testing.T, s *team, change func(o *Options)) *app {
	t.Helper()
	if s != nil {
		if err := keys.Save(keys.Link{Server: s.URL, Team: "Acme", Device: "Dana’s MacBook Air", Key: "oad_key"}); err != nil {
			t.Fatal(err)
		}
	}
	mail := pretend.NewMail(pretend.Letter{From: "Priya Nair", Subject: "Friday", At: "10:12", Text: "Does Friday still work for you?"})
	a := &app{t: t, mail: mail, on: pretend.New(&mail.Program), news: make(chan struct{})}
	o := Options{System: &dana{}, Hands: a.on, Called: "Mac", Version: "1", Show: func(now Shows) {
		a.seen.Lock()
		defer a.seen.Unlock()
		a.now, a.all = now, append(a.all, now)
		close(a.news)
		a.news = make(chan struct{})
	}}
	if change != nil {
		change(&o)
	}
	a.Shell = New(o)
	ctx, stop := context.WithCancel(t.Context())
	over := make(chan struct{})
	go func() {
		defer close(over)
		if err := a.Run(ctx); err != nil {
			t.Errorf("it ends with %v", err)
		}
	}()
	t.Cleanup(func() { stop(); <-over })
	if s != nil {
		a.until("it is linked", func(now Shows) bool { return now.Linked != nil && now.Linked.Person == "Dana" })
		s.until(t, "it listens", func() bool { return s.hears })
	}
	return a
}

// until waits for something at the server.
func (s *team) until(t *testing.T, what string, is func() bool) {
	t.Helper()
	for began := time.Now(); time.Since(began) < 10*time.Second; time.Sleep(5 * time.Millisecond) {
		s.mu.Lock()
		ok := is()
		s.mu.Unlock()
		if ok {
			return
		}
	}
	t.Fatalf("it never came: %s; said %+v, decided %q, stopped %q", what, s.said, s.decided, s.stopped)
}

// until waits for something to be on show, and gives all that is with it.
func (a *app) until(what string, is func(Shows) bool) Shows {
	a.t.Helper()
	for late := time.After(10 * time.Second); ; {
		a.seen.Lock()
		now, news := a.now, a.news
		a.seen.Unlock()
		if is(now) {
			return now
		}
		select {
		case <-news:
		case <-late:
			b, _ := json.MarshalIndent(now, "", " ")
			a.t.Fatalf("it never came: %s; it shows\n%s", what, b)
		}
	}
}

func (a *app) does(d Does) { a.Do(a.t.Context(), d) }

// asked waits for a question that has something in its title.
func (a *app) asked(title string) *Ask {
	a.t.Helper()
	return a.until("“"+title+"” is asked", func(now Shows) bool { return now.Ask != nil && strings.Contains(now.Ask.Title, title) }).Ask
}

// says is what is on show with a text in it.
func says(text string) func(Shows) bool {
	return func(now Shows) bool {
		return slices.ContainsFunc(now.Talk, func(e Entry) bool { return strings.Contains(e.Title+"\n"+e.Text, text) })
	}
}

// lines is what is on show of the talk, a line each.
func lines(now Shows) []string {
	out := []string{}
	for _, e := range now.Talk {
		s := string(e.Kind) + " "
		if e.Who != "" {
			s += e.Who + ": "
		}
		if e.Title != "" {
			s += e.Title + ". "
		}
		out = append(out, strings.TrimSpace(s+e.Text))
	}
	return out
}

// desk is a computer with nothing on it but a note.
func desk() *pretend.Computer { return pretend.New(&pretend.Program{App: act.App{Name: "Notes"}}) }

func equal[T comparable](t *testing.T, what string, got, want []T) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n%v\nwant:\n%v", what, got, want)
	}
}

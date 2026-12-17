package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/middleware"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

type fakeAppCalls struct {
	mu     sync.Mutex
	got    []AppCall
	answer json.RawMessage
	err    error
	// delay is how long a call takes, unless its request ends first.
	delay time.Duration
	// window is what the caller says a call may take.
	window time.Duration
}

func (f *fakeAppCalls) Window() time.Duration { return f.window }

func (f *fakeAppCalls) Call(ctx context.Context, c AppCall) (json.RawMessage, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(f.delay):
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, c)
	return f.answer, f.err
}

const appHash = "5f0c8b4ad7e3b7c1c0de4a7b5a1f8e2d9c6b3a0f1e2d3c4b5a69788766554433"

const appCSP = `{"connectDomains":["https://api.example"]}`

// withApp gives the fixture's conversation an app event, shown by run at
// seq 4 with what it asked to reach, its server (apps on) and its kept
// page; it returns the app's ref.
func (f *fixture) withApp(run uuid.UUID) string {
	server := uuid.New()
	f.store.servers = map[uuid.UUID]db.McpServer{server: {ID: server, TeamID: f.teamID, Name: "charts", Apps: true}}
	f.store.apps = map[appKey]db.GetAppEventRow{{run, 4, f.sessionID}: {RunID: run, Seq: 4, Payload: appEvent(server, appCSP)}}
	f.store.pages = map[string]string{f.teamID.String() + ":" + appHash: "<p>a chart</p>"}
	return AppRef(run, 4)
}

func appEvent(server uuid.UUID, csp string) []byte {
	e := map[string]any{
		"tool_call_id": "c1", "agent": "charts", "server": "charts", "tool": "chart", "page": appHash,
		"server_id": server.String(),
	}
	if csp != "" {
		e["csp"] = json.RawMessage(csp)
	}
	payload, _ := json.Marshal(e)
	return payload
}

func (f *fixture) app(ref, what string) string {
	return f.session() + "/apps/" + ref + "/" + what
}

// Anyone who reads the conversation is handed the page its app event names,
// as it was kept, with what it asked to reach.
func TestAnAppsPageIsHandedToWhoeverReadsTheConversation(t *testing.T) {
	f := newFixture(t)
	ref := f.withApp(uuid.New())

	rec := f.get(t, f.app(ref, "page"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var got appPageBody
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.HTML != "<p>a chart</p>" || got.Page != appHash || string(got.CSP) != appCSP {
		t.Errorf("handed %+v", got)
	}
	if rec.Header().Get("ETag") != `"`+appHash+`"` {
		t.Errorf("ETag %q, want the page's hash", rec.Header().Get("ETag"))
	}
	if len(f.store.touched) != 1 || f.store.touched[0] != (db.TouchAppPageParams{TeamID: f.teamID, Sha256: appHash}) {
		t.Errorf("touched %+v, want the page read kept longer", f.store.touched)
	}
}

// The same page shown by two events, each asking to reach somewhere else,
// is handed with what its own event asked for: the page is kept once, what
// it asks is its event's.
func TestAnAppsPageIsHandedWithItsOwnEventsCSP(t *testing.T) {
	f := newFixture(t)
	run := uuid.New()
	f.withApp(run)
	var server uuid.UUID
	for id := range f.store.servers {
		server = id
	}
	f.store.apps[appKey{run, 5, f.sessionID}] = db.GetAppEventRow{RunID: run, Seq: 5, Payload: appEvent(server, `{"connectDomains":["https://other.example"]}`)}
	f.store.apps[appKey{run, 6, f.sessionID}] = db.GetAppEventRow{RunID: run, Seq: 6, Payload: appEvent(server, "")}

	for seq, want := range map[int32]string{4: appCSP, 5: `{"connectDomains":["https://other.example"]}`, 6: ""} {
		rec := f.get(t, f.app(AppRef(run, seq), "page"))
		var got appPageBody
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("seq %d: status %d, %v", seq, rec.Code, err)
		}
		if string(got.CSP) != want {
			t.Errorf("seq %d handed csp %s, want %s", seq, got.CSP, want)
		}
	}
}

// A client that has the page is told so, and the page is kept longer all
// the same: it is in use.
func TestAnAppsPageAClientHasIsNotSentAgain(t *testing.T) {
	f := newFixture(t)
	ref := f.withApp(uuid.New())

	rec := f.doWith(t, http.MethodGet, f.app(ref, "page"), nil, http.Header{"If-None-Match": {`"` + appHash + `"`}})
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Fatalf("status %d, body %q; want 304 and nothing", rec.Code, rec.Body)
	}
	if len(f.store.touched) != 1 {
		t.Errorf("touched %d times, want once", len(f.store.touched))
	}
	other := f.doWith(t, http.MethodGet, f.app(ref, "page"), nil, http.Header{"If-None-Match": {`"another"`}})
	if other.Code != http.StatusOK {
		t.Errorf("another etag: status %d, want the page", other.Code)
	}
}

// An ETag names the page however a client sends it: weak, in a list, in
// several lines, or any; another, a bare hash, or a weak prefix in the
// wrong case names it not.
func TestAnAppsPageIsKnownByItsETagHoweverItIsSent(t *testing.T) {
	etag := `"` + appHash + `"`
	for _, c := range []struct {
		name   string
		header []string
		want   int
	}{
		{"strong", []string{etag}, http.StatusNotModified},
		{"weak", []string{"W/" + etag}, http.StatusNotModified},
		{"in a list", []string{`"other", ` + etag}, http.StatusNotModified},
		{"weak in a list", []string{`"other",W/` + etag}, http.StatusNotModified},
		{"any", []string{"*"}, http.StatusNotModified},
		{"any in a list", []string{`*, "other"`}, http.StatusNotModified},
		{"a trailing comma", []string{etag + ","}, http.StatusNotModified},
		{"in a second line", []string{`"other"`, etag}, http.StatusNotModified},
		{"another", []string{`"other"`}, http.StatusOK},
		{"a bare hash", []string{appHash}, http.StatusOK},
		{"a weak prefix in lower case", []string{"w/" + etag}, http.StatusOK},
		{"empty", []string{""}, http.StatusOK},
		{"a quote missing", []string{`W/"other", "` + appHash}, http.StatusOK},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			ref := f.withApp(uuid.New())
			rec := f.doWith(t, http.MethodGet, f.app(ref, "page"), nil, http.Header{"If-None-Match": c.header})
			if rec.Code != c.want {
				t.Errorf("status %d, want %d", rec.Code, c.want)
			}
			if rec.Header().Get("ETag") != etag {
				t.Errorf("ETag %q", rec.Header().Get("ETag"))
			}
		})
	}
}

// A page the cleanup deleted is not found, though the client names its
// ETag: told it had it, its app would never fall back to the call's words.
func TestAnAppsPageDeletedIsNotFoundThoughItsETagIsSent(t *testing.T) {
	for _, header := range []string{`"` + appHash + `"`, "*"} {
		f := newFixture(t)
		ref := f.withApp(uuid.New())
		f.store.pages = nil
		rec := f.doWith(t, http.MethodGet, f.app(ref, "page"), nil, http.Header{"If-None-Match": {header}})
		if rec.Code != http.StatusNotFound || rec.Header().Get("ETag") != "" {
			t.Errorf("%s: status %d, ETag %q; want 404 and none", header, rec.Code, rec.Header().Get("ETag"))
		}
	}
}

// A page whose keep could not be read is read whole: its ETag cannot say
// whether it is still kept.
func TestAnAppsPageIsReadWholeWhenItsKeepIsNotKnown(t *testing.T) {
	f := newFixture(t)
	ref := f.withApp(uuid.New())
	f.store.touchErr = errors.New("the database is read-only")
	rec := f.doWith(t, http.MethodGet, f.app(ref, "page"), nil, http.Header{"If-None-Match": {`"` + appHash + `"`}})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "a chart") {
		t.Errorf("status %d, body %q; want the page", rec.Code, rec.Body)
	}
	if len(f.store.touched) != 1 {
		t.Errorf("touched %d times, want once", len(f.store.touched))
	}
}

// A page that could not be read carries no ETag or caching: a client keeps
// nothing it was not handed.
func TestAnAppsPageNotReadIsNotMarkedForKeeping(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(f *fixture)
		want  int
	}{
		{"not kept", func(f *fixture) { f.store.pages = nil }, http.StatusNotFound},
		{"broken", func(f *fixture) { f.store.pageErr = errors.New("the database went away") }, http.StatusInternalServerError},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			ref := f.withApp(uuid.New())
			c.setup(f)
			rec := f.get(t, f.app(ref, "page"))
			if rec.Code != c.want || rec.Header().Get("ETag") != "" || rec.Header().Get("Cache-Control") != "" {
				t.Errorf("status %d, ETag %q, Cache-Control %q; want %d and neither", rec.Code, rec.Header().Get("ETag"), rec.Header().Get("Cache-Control"), c.want)
			}
		})
	}
}

// A 304 for a client that has gone touches the page all the same.
func TestAnAppsPageHadIsKeptLongerThoughItsClientLeft(t *testing.T) {
	f := newFixture(t)
	ref := f.withApp(uuid.New())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	f.ctx = ctx
	f.headers = http.Header{"If-None-Match": {`"` + appHash + `"`}}
	if rec := f.get(t, f.app(ref, "page")); rec.Code != http.StatusNotModified {
		t.Fatalf("status %d, want 304", rec.Code)
	}
	if len(f.store.touched) != 1 || f.store.touchedDone {
		t.Errorf("touched %d times, with an ended context %v; want once, live", len(f.store.touched), f.store.touchedDone)
	}
	if w := f.store.touchWithin; w <= pageTouchTime-time.Second || w > pageTouchTime {
		t.Errorf("the touch was given %v, want %v", w, pageTouchTime)
	}
}

// A call asked for in another team's conversation, or another person's the
// caller may not read, is not found: none is made, and the answer keeps
// the server's own deadline. (Nobody signed in is the authentication
// middleware's 401, before any route.)
func TestAnAppsCallOutsideItsConversationIsNeverMade(t *testing.T) {
	for _, c := range []struct {
		name  string
		path  func(f *fixture, ref string) string
		setup func(f *fixture)
		want  int
	}{
		{"another team's", func(f *fixture, ref string) string {
			return "/teams/" + uuid.NewString() + "/sessions/" + f.sessionID.String() + "/apps/" + ref + "/calls"
		}, func(*fixture) {}, http.StatusNotFound},
		{"another person's", func(f *fixture, ref string) string { return f.app(ref, "calls") }, func(f *fixture) {
			f.store.sessions[0].UserID = new(uuid.New())
		}, http.StatusNotFound},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			f.dashboardSession()
			ref := f.withApp(uuid.New())
			calls := &fakeAppCalls{answer: json.RawMessage(`{}`)}
			f.apps = calls
			c.setup(f)
			rec := f.held(t, c.path(f, ref), map[string]any{"name": "chart", "consent": "once"})
			if rec.Code != c.want || len(calls.got) != 0 || len(rec.moves) != 0 {
				t.Errorf("status %d, %d calls made, deadline moved %d times; want %d, none and none",
					rec.Code, len(calls.got), len(rec.moves), c.want)
			}
		})
	}
}

// Retry-After is the wait in whole seconds, rounded up, one at least.
func TestRetryAfterIsTheWaitRoundedUp(t *testing.T) {
	t.Parallel()
	for wait, want := range map[time.Duration]string{
		0: "1", time.Millisecond: "1", time.Second: "1", time.Second + time.Millisecond: "2", time.Minute: "60",
	} {
		if got := (&AppBusy{Wait: wait}).retryAfter(); got != want {
			t.Errorf("wait %v: Retry-After %s, want %s", wait, got, want)
		}
	}
}

// A page read by a client that has gone is kept longer all the same: it was
// read.
func TestAnAppsPageReadIsKeptLongerThoughItsClientLeft(t *testing.T) {
	f := newFixture(t)
	ref := f.withApp(uuid.New())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	f.ctx = ctx
	f.get(t, f.app(ref, "page"))
	if len(f.store.touched) != 1 || f.store.touchedDone {
		t.Errorf("touched %d times, with an ended context %v; want once, live", len(f.store.touched), f.store.touchedDone)
	}
}

// A page that cannot be kept longer is handed all the same.
func TestAnAppsPageIsHandedWhenItCannotBeKeptLonger(t *testing.T) {
	f := newFixture(t)
	ref := f.withApp(uuid.New())
	f.store.touchErr = errors.New("the database is read-only")

	if rec := f.get(t, f.app(ref, "page")); rec.Code != http.StatusOK {
		t.Errorf("status %d, want the page", rec.Code)
	}
}

// A ref that is not one, one of another conversation, or a page that is not
// kept, is not found; another's direct conversation is not found at all.
func TestAnAppsPageIsFoundOnlyInItsConversation(t *testing.T) {
	run := uuid.New()
	for name, c := range map[string]struct {
		ref   func(f *fixture) string
		setup func(f *fixture)
		want  int
	}{
		"not a ref":           {func(*fixture) string { return "chart" }, nil, http.StatusBadRequest},
		"a seq of zero":       {func(*fixture) string { return run.String() + ":0" }, nil, http.StatusBadRequest},
		"another event":       {func(*fixture) string { return AppRef(run, 5) }, nil, http.StatusNotFound},
		"another run":         {func(*fixture) string { return AppRef(uuid.New(), 4) }, nil, http.StatusNotFound},
		"its page not kept":   {func(f *fixture) string { return AppRef(run, 4) }, func(f *fixture) { f.store.pages = nil }, http.StatusNotFound},
		"someone else's chat": {func(f *fixture) string { return AppRef(run, 4) }, func(f *fixture) { f.store.sessions[0].UserID = new(uuid.New()) }, http.StatusNotFound},
		"its server's apps off": {func(*fixture) string { return AppRef(run, 4) }, func(f *fixture) {
			for id, s := range f.store.servers {
				s.Apps = false
				f.store.servers[id] = s
			}
		}, http.StatusNotFound},
		"its server deleted": {func(*fixture) string { return AppRef(run, 4) }, func(f *fixture) { f.store.servers = nil }, http.StatusNotFound},
		"its server another team's": {func(*fixture) string { return AppRef(run, 4) }, func(f *fixture) {
			for id, s := range f.store.servers {
				s.TeamID = uuid.New()
				f.store.servers[id] = s
			}
		}, http.StatusNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.withApp(run)
			if c.setup != nil {
				c.setup(f)
			}
			if rec := f.get(t, f.app(c.ref(f), "page")); rec.Code != c.want {
				t.Errorf("status %d, want %d: %s", rec.Code, c.want, rec.Body)
			}
		})
	}
}

// The conversation's person's call is handed on whole, and the server's
// answer handed back as it came.
func TestAnAppsCallIsTheConversationsPersons(t *testing.T) {
	f := newFixture(t)
	f.dashboardSession()
	run := uuid.New()
	ref := f.withApp(run)
	calls := &fakeAppCalls{answer: json.RawMessage(`{"content":[{"type":"text","text":"ran"}],"isError":false}`)}
	f.apps = calls

	rec := f.do(t, http.MethodPost, f.app(ref, "calls"), map[string]any{
		"name": "chart", "arguments": map[string]any{"q": "spend"}, "consent": "conversation",
	})
	if rec.Code != http.StatusOK || rec.Body.String() != string(calls.answer) {
		t.Fatalf("status %d, body %s; want the answer as it came", rec.Code, rec.Body)
	}
	if len(calls.got) != 1 {
		t.Fatalf("made %d calls, want 1", len(calls.got))
	}
	c := calls.got[0]
	if c.TeamID != f.teamID || c.SessionID != f.sessionID || c.RunID != run || c.Seq != 4 || c.Ref != ref ||
		c.By != f.caller.ID || c.Tool != "chart" || string(c.Arguments) != `{"q":"spend"}` || c.Consent != "conversation" {
		t.Errorf("handed on %+v", c)
	}
}

// Nobody acts through an app in a conversation that is not theirs, or not
// on the dashboard, and a request that is not one is refused, all before a
// call is made.
func TestAnAppsCallIsRefusedBeforeItIsMade(t *testing.T) {
	for name, c := range map[string]struct {
		setup func(f *fixture)
		body  any
		want  int
	}{
		"not the person's": {func(f *fixture) {
			f.dashboardSession()
			f.store.sessions[0].UserID = new(uuid.New())
			f.authz.moderator = true // reads every conversation, and still may not act
		}, map[string]any{"name": "chart"}, http.StatusForbidden},
		"not on the dashboard": {func(*fixture) {}, map[string]any{"name": "chart"}, http.StatusConflict},
		"a schedule's": {func(f *fixture) {
			f.dashboardSession()
			f.store.sessions[0].ScheduleID = new(uuid.New())
		}, map[string]any{"name": "chart"}, http.StatusConflict},
		"a watcher's": {func(f *fixture) {
			f.dashboardSession()
			f.store.sessions[0].WatcherID = new(uuid.New())
		}, map[string]any{"name": "chart"}, http.StatusConflict},
		"no run:write": {func(f *fixture) {
			f.dashboardSession()
			f.authz.noRunWrite = true
		}, map[string]any{"name": "chart"}, http.StatusForbidden},
		"no tool named": {func(f *fixture) { f.dashboardSession() }, map[string]any{}, http.StatusBadRequest},
		"not JSON":      {func(f *fixture) { f.dashboardSession() }, "not json", http.StatusBadRequest},
		"a name too long": {
			func(f *fixture) { f.dashboardSession() },
			map[string]any{"name": strings.Repeat("a", 129)},
			http.StatusBadRequest,
		},
		"consent of another kind": {
			func(f *fixture) { f.dashboardSession() },
			map[string]any{"name": "chart", "consent": "always"},
			http.StatusBadRequest,
		},
		"arguments not an object": {
			func(f *fixture) { f.dashboardSession() },
			map[string]any{"name": "chart", "arguments": []int{1}},
			http.StatusBadRequest,
		},
		"a field it does not know": {
			func(f *fixture) { f.dashboardSession() },
			map[string]any{"name": "chart", "server": "other"},
			http.StatusBadRequest,
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			ref := f.withApp(uuid.New())
			calls := &fakeAppCalls{answer: json.RawMessage(`{}`)}
			f.apps = calls
			c.setup(f)
			rec := f.held(t, f.app(ref, "calls"), c.body)
			if rec.Code != c.want {
				t.Errorf("status %d, want %d: %s", rec.Code, c.want, rec.Body)
			}
			if len(calls.got) != 0 || len(rec.moves) != 0 {
				t.Errorf("made %d calls, deadline moved %d times; want none and none", len(calls.got), len(rec.moves))
			}
		})
	}
}

// A call by a ref that is not one is refused before it is made, and the
// answer keeps the server's own deadline.
func TestAnAppsCallByARefThatIsNotOneIsRefused(t *testing.T) {
	f := newFixture(t)
	f.dashboardSession()
	calls := &fakeAppCalls{answer: json.RawMessage(`{}`)}
	f.apps = calls
	rec := f.held(t, f.app("x:1", "calls"), map[string]any{"name": "chart"})
	if rec.Code != http.StatusBadRequest || len(calls.got) != 0 || len(rec.moves) != 0 {
		t.Errorf("status %d, %d calls made, deadline moved %d times; want 400, none and none",
			rec.Code, len(calls.got), len(rec.moves))
	}
}

// What the caller makes of a call is told in its own status: gone, not
// yet agreed to, refused and why, or not answered; and whatever it was,
// the answer was held for the call, then given a fresh budget.
func TestAnAppsCallSaysWhatBecameOfIt(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		want int
		body string
	}{
		"gone":         {ErrAppGone, http.StatusNotFound, "not found"},
		"not yet":      {errors.Join(ErrConsentRequired, errors.New("x")), http.StatusConflict, "consent_required"},
		"refused":      {&AppRefused{Reason: "this server's apps are turned off"}, http.StatusForbidden, "this server's apps are turned off"},
		"not answered": {errors.Join(ErrAppUnanswered, errors.New("dial")), http.StatusBadGateway, "the server did not answer the call"},
		"too often":    {&AppBusy{Wait: 2500 * time.Millisecond, Reason: "calling too often"}, http.StatusTooManyRequests, "calling too often"},
		"broken":       {errors.New("the database went away"), http.StatusInternalServerError, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.dashboardSession()
			ref := f.withApp(uuid.New())
			f.apps = &fakeAppCalls{err: c.err, window: time.Minute}
			rec := f.held(t, f.app(ref, "calls"), map[string]any{"name": "chart"})
			heldThenFresh(t, rec.moves, time.Minute)
			if rec.Code != c.want || !strings.Contains(rec.Body.String(), c.body) {
				t.Errorf("status %d, body %q; want %d, %q", rec.Code, rec.Body, c.want, c.body)
			}
			if c.want == http.StatusTooManyRequests && rec.Header().Get("Retry-After") != "3" {
				t.Errorf("Retry-After %q, want the wait rounded up, 3", rec.Header().Get("Retry-After"))
			}
			if c.want == http.StatusInternalServerError && strings.Contains(rec.Body.String(), "database") {
				t.Errorf("a broken call told the caller %q", rec.Body)
			}
		})
	}
}

// A brain that makes no app calls serves none.
func TestNoAppCallsAreServedWithoutACaller(t *testing.T) {
	f := newFixture(t)
	f.dashboardSession()
	ref := f.withApp(uuid.New())
	if rec := f.held(t, f.app(ref, "calls"), map[string]any{"name": "chart"}); rec.Code != http.StatusNotFound || len(rec.moves) != 0 {
		t.Errorf("status %d, deadline moved %d times; want 404 and none", rec.Code, len(rec.moves))
	}
}

// A ref reads back only as AppRef writes it.
func TestAnAppRefReadsBackOnlyAsWritten(t *testing.T) {
	run := uuid.New()
	if id, seq, ok := parseAppRef(AppRef(run, 12)); !ok || id != run || seq != 12 {
		t.Errorf("read back %v %d %v", id, seq, ok)
	}
	for _, bad := range []string{
		"", run.String(), run.String() + ":", run.String() + ":-1", run.String() + ":01",
		run.String() + ":2147483648", strings.ToUpper(run.String()) + ":1", "x:1", run.String() + ":1:2",
	} {
		if _, _, ok := parseAppRef(bad); ok {
			t.Errorf("%q read as a ref", bad)
		}
	}
}

// deadlines records how far each move of an answer's write deadline was,
// from when it was made.
type deadlines struct {
	*httptest.ResponseRecorder
	moves []time.Duration
}

func (d *deadlines) SetWriteDeadline(to time.Time) error {
	d.moves = append(d.moves, time.Until(to))
	return nil
}

// held is a POST to path, its write deadline's moves recorded.
func (f *fixture) held(t *testing.T, path string, body any) *deadlines {
	t.Helper()
	rec := &deadlines{ResponseRecorder: httptest.NewRecorder()}
	f.doTo(t, rec, http.MethodPost, path, body, nil)
	return rec
}

// heldThenFresh is whether the deadline was held for the caller's window
// and a write's budget, then moved to a fresh budget alone.
func heldThenFresh(t *testing.T, moves []time.Duration, window time.Duration) {
	t.Helper()
	if len(moves) != 2 {
		t.Fatalf("deadline moved %d times, want twice", len(moves))
	}
	if held, want := moves[0], window+api.WriteBudget; held <= want-time.Second || held > want {
		t.Errorf("held for %v, want %v", held, want)
	}
	if then := moves[1]; then <= api.WriteBudget-time.Second || then > api.WriteBudget {
		t.Errorf("then %v to write, want %v", then, api.WriteBudget)
	}
}

// An app's call is held open for as long as its caller says it may take,
// and then given a fresh budget to write its answer.
func TestAnAppsCallIsHeldOpenAsLongAsItMayTake(t *testing.T) {
	f := newFixture(t)
	f.dashboardSession()
	ref := f.withApp(uuid.New())
	f.apps = &fakeAppCalls{answer: json.RawMessage(`{"content":[]}`), window: 7 * time.Minute}
	made := f.held(t, f.app(ref, "calls"), map[string]any{"name": "chart"})
	if made.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", made.Code)
	}
	heldThenFresh(t, made.moves, 7*time.Minute)
}

// A call slower than the server's read and write timeouts is still
// answered, through the request log as the server mounts its routes.
func TestAnAppsCallSlowerThanTheServersTimeoutsIsAnswered(t *testing.T) {
	f := newFixture(t)
	f.dashboardSession()
	ref := f.withApp(uuid.New())
	f.apps = &fakeAppCalls{answer: json.RawMessage(`{"content":[{"type":"text","text":"ran"}]}`), delay: 300 * time.Millisecond, window: time.Second}
	caller := f.caller
	srv := httptest.NewUnstartedServer(middleware.LogRequests(discardLogger())(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.handler(t).ServeHTTP(w, r.WithContext(auth.WithUser(r.Context(), caller)))
	})))
	srv.Config.WriteTimeout = 100 * time.Millisecond
	srv.Config.ReadTimeout = 100 * time.Millisecond
	srv.Start()
	t.Cleanup(srv.Close)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+f.app(ref, "calls"), strings.NewReader(`{"name":"chart"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("the answer was cut off: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("the answer was cut off: %v", err)
	}
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "ran") {
		t.Errorf("status %d, body %q; want the answer", resp.StatusCode, body)
	}
}

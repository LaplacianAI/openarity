package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// fakeInbox records what it is handed and answers with out, or err.
type fakeInbox struct {
	got []gateway.Delivery
	chs []gateway.Channel
	out gateway.Delivered
	err error
}

func (f *fakeInbox) DeliverOne(_ context.Context, ch gateway.Channel, m gateway.Delivery) (gateway.Delivered, error) {
	f.got = append(f.got, m)
	f.chs = append(f.chs, ch)
	return f.out, f.err
}

func (f *fixture) do(t *testing.T, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	return f.doWith(t, method, path, body, nil)
}

// doWith is do with the request's headers besides.
func (f *fixture) doWith(t *testing.T, method, path string, body any, headers http.Header) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	f.doTo(t, rec, method, path, body, headers)
	return rec
}

// handler is the package's routes behind the real guard, as do serves them.
func (f *fixture) handler(t *testing.T) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	New(discardLogger(), f.store, f.authz, f.objects, f.inbox, gateway.NewIngest(f.uploads, f.uploads, nil, discardLogger()), f.apps).
		Register(mux, api.NewGuard(routes(t), f.authz, liveTeams{}, discardLogger()))
	return mux
}

// doTo is doWith, answered into w.
func (f *fixture) doTo(t *testing.T, w http.ResponseWriter, method, path string, body any, headers http.Header) {
	t.Helper()
	mux := f.handler(t)

	var raw []byte
	if s, ok := body.(string); ok {
		raw = []byte(s)
	} else {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequestWithContext(t.Context(), method, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header[k] = v
	}
	if f.caller != nil {
		req = req.WithContext(auth.WithUser(req.Context(), f.caller))
	}
	mux.ServeHTTP(w, req)
}

// dashboardSession makes the fixture's session one on the dashboard, held by
// the caller, and returns its ref.
func (f *fixture) dashboardSession() string {
	ref := f.caller.ID.String() + ":first"
	f.store.sessions[0].ChannelID = &f.dashboardID
	f.store.sessions[0].ProviderRef = &ref
	return ref
}

func decodeSaid(t *testing.T, rec *httptest.ResponseRecorder) said {
	t.Helper()
	var out said
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decoding %s: %v", rec.Body, err)
	}
	return out
}

func TestStartingAConversationDeliversItsFirstMessageToTheDashboard(t *testing.T) {
	f := newFixture(t)
	run := uuid.New()
	f.inbox.out = gateway.Delivered{Session: uuid.New(), Message: uuid.New(), Run: run}

	rec := f.do(t, http.MethodPost, f.teamSessions(), sayRequest{Text: "why did the deploy fail?", Key: "k1", AgentID: &f.agentID})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	got := decodeSaid(t, rec)
	if got.RunID == nil || *got.RunID != run || got.Steered || got.SessionID != f.inbox.out.Session {
		t.Fatalf("answered %+v", got)
	}

	m := f.inbox.got[0]
	me := f.caller.ID.String()
	switch {
	case f.inbox.chs[0].ID != f.dashboardID || f.inbox.chs[0].TeamID != f.teamID:
		t.Errorf("delivered to channel %+v, want the team's dashboard", f.inbox.chs[0])
	case m.UserID != f.caller.ID || m.Author.Ref != me:
		t.Errorf("delivered as %v / %q, want the caller", m.UserID, m.Author.Ref)
	case m.Session.Kind != gateway.SessionDirect:
		t.Errorf("a %s session, want direct", m.Session.Kind)
	case m.Session.Ref != me+":k1" || m.ExternalID != me+":k1":
		t.Errorf("ref %q, external id %q; want both named by the caller and the key", m.Session.Ref, m.ExternalID)
	case m.Text != "why did the deploy fail?":
		t.Errorf("text %q", m.Text)
	}
	if err := m.Validate(); err != nil {
		t.Errorf("the delivery is not one the gateway accepts: %v", err)
	}
}

// A retry carries the same key: the inbox drops it as the duplicate it is,
// and the caller is told what was stored the first time.
func TestASendRetriedWithItsKeyAnswersWhatWasStored(t *testing.T) {
	f := newFixture(t)
	me := f.caller.ID.String()
	first := db.Message{ID: uuid.New(), ChannelID: f.dashboardID, SessionID: uuid.New(), ExternalID: me + ":k1"}
	f.store.messages = append(f.store.messages, first)
	f.inbox.out = gateway.Delivered{Session: first.SessionID}

	rec := f.do(t, http.MethodPost, f.teamSessions(), sayRequest{Text: "again", Key: "k1", AgentID: &f.agentID})
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if got := decodeSaid(t, rec); got.MessageID != first.ID || got.SessionID != first.SessionID || got.RunID != nil {
		t.Fatalf("answered %+v, want the message stored first", got)
	}
}

// A retry of a start stored before is that start, even when the agent it
// named has been deleted since: 200 with what was stored, nothing delivered
// again, rather than a 400 for an agent the team no longer has.
func TestAStartRetriedAfterItsAgentIsGoneAnswersWhatWasStored(t *testing.T) {
	f := newFixture(t)
	first := db.Message{ID: uuid.New(), ChannelID: f.dashboardID, SessionID: uuid.New(), ExternalID: f.caller.ID.String() + ":k1"}
	f.store.messages = append(f.store.messages, first)
	gone := uuid.New()

	rec := f.do(t, http.MethodPost, f.teamSessions(), sayRequest{Text: "again", Key: "k1", AgentID: &gone})
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s; want 200, the start stored before", rec.Code, rec.Body)
	}
	if got := decodeSaid(t, rec); got.MessageID != first.ID || got.SessionID != first.SessionID {
		t.Errorf("answered %+v, want the message stored first", got)
	}
	if len(f.inbox.got) != 0 {
		t.Errorf("delivered %d messages, want none", len(f.inbox.got))
	}
}

// A retry is only the caller's own, on their own team: the same key sent
// before by another person, or by them on another team's dashboard, is not
// theirs to be answered with, and the start begins afresh.
func TestARetryKeyIsTheCallersOwnOnTheirTeam(t *testing.T) {
	for name, stored := range map[string]func(*fixture) db.Message{
		"another person's": func(f *fixture) db.Message {
			return db.Message{ID: uuid.New(), ChannelID: f.dashboardID, SessionID: uuid.New(), ExternalID: uuid.NewString() + ":k1"}
		},
		"on another team": func(f *fixture) db.Message {
			return db.Message{ID: uuid.New(), ChannelID: uuid.New(), SessionID: uuid.New(), ExternalID: f.caller.ID.String() + ":k1"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			other := stored(f)
			f.store.messages = append(f.store.messages, other)
			f.inbox.out = gateway.Delivered{Session: uuid.New(), Message: uuid.New()}

			rec := f.do(t, http.MethodPost, f.teamSessions(), sayRequest{Text: "hi", Key: "k1", AgentID: &f.agentID})
			if rec.Code != http.StatusCreated || len(f.inbox.got) != 1 {
				t.Fatalf("%d %q, delivered %d; want 201 and a fresh start", rec.Code, rec.Body, len(f.inbox.got))
			}
			if got := decodeSaid(t, rec); got.MessageID == other.ID || got.SessionID == other.SessionID {
				t.Errorf("answered %+v, the other start's", got)
			}
		})
	}
}

// A start whose earlier copy cannot be read is a failure of ours, a 500,
// rather than a 400 that would tell a retry its agent is gone.
func TestAStartWhoseRetryCannotBeReadFails(t *testing.T) {
	f := newFixture(t)
	f.store.messageErr = errors.New("connection reset")
	gone := uuid.New()

	rec := f.do(t, http.MethodPost, f.teamSessions(), sayRequest{Text: "again", Key: "k1", AgentID: &gone})
	if rec.Code != http.StatusInternalServerError || len(f.inbox.got) != 0 {
		t.Errorf("%d %q, delivered %d; want 500 and nothing delivered", rec.Code, rec.Body, len(f.inbox.got))
	}
}

// An agent deleted between the check and the conversation's insert is
// refused by the conversation's key as the check would refuse it: 400, not
// a failure of the brain's.
func TestAnAgentGoneBeforeItsConversationIsMadeIsRefused(t *testing.T) {
	for _, key := range []string{"sessions_agent_fkey", "sessions_agent_in_team"} {
		t.Run(key, func(t *testing.T) {
			f := newFixture(t)
			f.inbox.err = fmt.Errorf("deliver: %w", &pgconn.PgError{Code: "23503", ConstraintName: key})

			rec := f.do(t, http.MethodPost, f.teamSessions(), sayRequest{Text: "hi", Key: "k", AgentID: &f.agentID})
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), api.NotTeamsAgent) {
				t.Errorf("%d %q; want 400 saying %q", rec.Code, rec.Body, api.NotTeamsAgent)
			}
		})
	}
}

func TestSendingInYourOwnDashboardConversation(t *testing.T) {
	f := newFixture(t)
	ref := f.dashboardSession()
	active := uuid.New()
	f.inbox.out = gateway.Delivered{Session: f.sessionID, Message: uuid.New(), Steered: active}

	rec := f.do(t, http.MethodPost, f.sessionMessages(), sayRequest{Text: "also check staging", Key: "k2"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if got := decodeSaid(t, rec); got.RunID == nil || *got.RunID != active || !got.Steered {
		t.Fatalf("answered %+v, want the working run, steered", got)
	}
	if m := f.inbox.got[0]; m.Session.Ref != ref || m.ExternalID != f.caller.ID.String()+":k2" {
		t.Fatalf("delivered to %q as %q", m.Session.Ref, m.ExternalID)
	}
}

// What you write is from your name, and from nobody's while you have none:
// never your email or your sign-in id.
func TestWhatYouWriteIsFromYourName(t *testing.T) {
	name, email := "Priya Nair", "priya@acme.test"
	for _, c := range []struct {
		name *string
		want string
	}{{&name, name}, {nil, ""}} {
		f := newFixture(t)
		f.dashboardSession()
		f.caller.Name, f.caller.Email = c.name, &email
		f.inbox.out = gateway.Delivered{Session: f.sessionID, Message: uuid.New()}
		if rec := f.do(t, http.MethodPost, f.sessionMessages(), sayRequest{Text: "hi", Key: "k"}); rec.Code != http.StatusAccepted {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
		if got := f.inbox.got[0].Author.DisplayName; got != c.want {
			t.Errorf("from %q, want %q", got, c.want)
		}
	}
}

// aSurface names a surface as its ui event's surface does.
const aSurface = "0b1c2d3e-0000-4000-8000-000000000001:9"

func ownConversation(f *fixture) { f.dashboardSession() }

// A choice in your own conversation is a tap: delivered as the gateway takes
// one from a channel, with no words of its own, which the brain writes.
func TestAChoiceInYourOwnConversationIsATap(t *testing.T) {
	f := newFixture(t)
	ref := f.dashboardSession()
	f.inbox.out = gateway.Delivered{Session: f.sessionID, Message: uuid.New(), Run: uuid.New()}

	rec := f.do(t, http.MethodPost, f.sessionMessages(), sayRequest{Key: "choice-1", Choice: &sayChoice{Surface: aSurface, Options: []int{1, 2}}})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	m := f.inbox.got[0]
	if m.Session.Ref != ref || m.Text != "" || m.Choice == nil || m.Choice.Surface != aSurface || !slices.Equal(m.Choice.Options, []int{1, 2}) {
		t.Fatalf("delivered %+v with choice %+v; want the tap alone", m.Inbound, m.Choice)
	}
}

// A choice the gateway refuses before storing it, naming nothing shown here
// or an option the surface lacks, is answered with why: 202, no message.
func TestARefusedChoiceSaysWhy(t *testing.T) {
	f := newFixture(t)
	f.dashboardSession()
	f.inbox.out = gateway.Delivered{Session: f.sessionID, Unanswered: "a choice on nothing shown in this conversation"}

	rec := f.do(t, http.MethodPost, f.sessionMessages(), sayRequest{Key: "choice-1", Choice: &sayChoice{Surface: aSurface, Options: []int{0}}})
	got := decodeSaid(t, rec)
	if rec.Code != http.StatusAccepted || got.MessageID != uuid.Nil || got.Unanswered != "a choice on nothing shown in this conversation" {
		t.Fatalf("status %d, answered %+v; want 202 with why and no message", rec.Code, got)
	}
}

// A retry of a choice stored before is the send it repeats, even when the
// inbox now refuses it (its sender may no longer start runs): 200, what was
// stored.
func TestARetriedChoiceAnswersWhatWasStoredThoughNowRefused(t *testing.T) {
	f := newFixture(t)
	f.dashboardSession()
	first := db.Message{ID: uuid.New(), ChannelID: f.dashboardID, SessionID: f.sessionID, ExternalID: f.caller.ID.String() + ":choice-1"}
	f.store.messages = append(f.store.messages, first)
	f.inbox.out = gateway.Delivered{Session: f.sessionID, Unanswered: "you may not start runs in this team"}

	rec := f.do(t, http.MethodPost, f.sessionMessages(), sayRequest{Key: "choice-1", Choice: &sayChoice{Surface: aSurface, Options: []int{0}}})
	if got := decodeSaid(t, rec); rec.Code != http.StatusOK || got.MessageID != first.ID {
		t.Fatalf("status %d, answered %+v; want 200 with the message stored first", rec.Code, got)
	}
}

func TestAMessageThatGetsNoAnswerSaysWhy(t *testing.T) {
	f := newFixture(t)
	f.dashboardSession()
	f.inbox.out = gateway.Delivered{Session: f.sessionID, Message: uuid.New(), Unanswered: "the team has no model set, so its hub cannot run"}

	rec := f.do(t, http.MethodPost, f.sessionMessages(), sayRequest{Text: "hello", Key: "k3"})
	if got := decodeSaid(t, rec); rec.Code != http.StatusAccepted || got.RunID != nil || !strings.Contains(got.Unanswered, "no model") {
		t.Fatalf("status %d, answered %+v", rec.Code, got)
	}
}

// Every refusal leaves the inbox untouched: nothing is said for someone else,
// on another channel, or that the brain would not store.
func TestSendingIsRefused(t *testing.T) {
	cases := []struct {
		name   string
		setup  func(f *fixture)
		path   func(f *fixture) string
		body   any
		status int
	}{
		{
			"a channel's conversation", func(f *fixture) {}, (*fixture).sessionMessages,
			sayRequest{Text: "hi", Key: "k"},
			http.StatusConflict,
		},
		{"a schedule's own conversation", func(f *fixture) {
			f.dashboardSession()
			f.store.sessions[0].ScheduleID = new(uuid.New())
		}, (*fixture).sessionMessages, sayRequest{Text: "hi", Key: "k"}, http.StatusConflict},
		{"someone else's conversation, read by a moderator", func(f *fixture) {
			f.dashboardSession()
			other := uuid.New()
			f.store.sessions[0].UserID = &other
			f.authz.moderator = true
		}, (*fixture).sessionMessages, sayRequest{Text: "hi", Key: "k"}, http.StatusForbidden},
		{"someone else's conversation", func(f *fixture) {
			f.dashboardSession()
			other := uuid.New()
			f.store.sessions[0].UserID = &other
		}, (*fixture).sessionMessages, sayRequest{Text: "hi", Key: "k"}, http.StatusNotFound},
		{"a conversation of another team", func(f *fixture) {
			f.dashboardSession()
			f.store.sessions[0].TeamID = uuid.New()
		}, (*fixture).sessionMessages, sayRequest{Text: "hi", Key: "k"}, http.StatusNotFound},
		{
			"a member who may not start runs", func(f *fixture) { f.authz.noRunWrite = true }, (*fixture).teamSessions,
			sayRequest{Text: "hi", Key: "k"},
			http.StatusForbidden,
		},
		{"blank text", func(f *fixture) {}, (*fixture).teamSessions, sayRequest{Text: " \n ", Key: "k"}, http.StatusBadRequest},
		{
			"text over 100 KiB", func(f *fixture) {}, (*fixture).teamSessions,
			sayRequest{Text: strings.Repeat("a", maxSaid+1), Key: "k"},
			http.StatusBadRequest,
		},
		{"a NUL", func(f *fixture) {}, (*fixture).teamSessions, sayRequest{Text: "a\x00b", Key: "k"}, http.StatusBadRequest},
		{"no key", func(f *fixture) {}, (*fixture).teamSessions, sayRequest{Text: "hi"}, http.StatusBadRequest},
		{"a key with a colon", func(f *fixture) {}, (*fixture).teamSessions, sayRequest{Text: "hi", Key: "a:b"}, http.StatusBadRequest},
		{
			"a key too long", func(f *fixture) {}, (*fixture).teamSessions,
			sayRequest{Text: "hi", Key: strings.Repeat("k", 65)},
			http.StatusBadRequest,
		},
		{"a body that is not JSON", func(f *fixture) {}, (*fixture).teamSessions, "{", http.StatusBadRequest},
		{
			"a choice that begins a conversation", func(f *fixture) {}, (*fixture).teamSessions,
			sayRequest{Key: "k", Choice: &sayChoice{Surface: aSurface, Options: []int{0}}},
			http.StatusBadRequest,
		},
		{
			"a choice with words beside it", ownConversation, (*fixture).sessionMessages,
			sayRequest{Text: "B", Key: "k", Choice: &sayChoice{Surface: aSurface, Options: []int{0}}},
			http.StatusBadRequest,
		},
		{
			"a choice of no option", ownConversation, (*fixture).sessionMessages,
			sayRequest{Key: "k", Choice: &sayChoice{Surface: aSurface}},
			http.StatusBadRequest,
		},
		{
			"a choice of more options than a surface has", ownConversation, (*fixture).sessionMessages,
			sayRequest{Key: "k", Choice: &sayChoice{Surface: aSurface, Options: make([]int, 13)}},
			http.StatusBadRequest,
		},
		{
			"a choice by a negative position", ownConversation, (*fixture).sessionMessages,
			sayRequest{Key: "k", Choice: &sayChoice{Surface: aSurface, Options: []int{-1}}},
			http.StatusBadRequest,
		},
		{
			"a choice naming an option twice", ownConversation, (*fixture).sessionMessages,
			sayRequest{Key: "k", Choice: &sayChoice{Surface: aSurface, Options: []int{1, 1}}},
			http.StatusBadRequest,
		},
		{
			"a choice past the last position", ownConversation, (*fixture).sessionMessages,
			sayRequest{Key: "k", Choice: &sayChoice{Surface: aSurface, Options: []int{12}}},
			http.StatusBadRequest,
		},
		{
			"a choice naming no surface", ownConversation, (*fixture).sessionMessages,
			sayRequest{Key: "k", Choice: &sayChoice{Options: []int{0}}},
			http.StatusBadRequest,
		},
		{
			"a choice naming a surface too long", ownConversation, (*fixture).sessionMessages,
			sayRequest{Key: "k", Choice: &sayChoice{Surface: strings.Repeat("a", 65), Options: []int{0}}},
			http.StatusBadRequest,
		},
		{
			"a choice with no key", ownConversation, (*fixture).sessionMessages,
			sayRequest{Choice: &sayChoice{Surface: aSurface, Options: []int{0}}},
			http.StatusBadRequest,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			c.setup(f)
			rec := f.do(t, http.MethodPost, c.path(f), c.body)
			if rec.Code != c.status {
				t.Fatalf("status %d, want %d: %s", rec.Code, c.status, rec.Body)
			}
			// Hidden or missing, the same words.
			if c.status == http.StatusNotFound && rec.Body.String() != notFoundBody {
				t.Errorf("a 404 said %q", rec.Body)
			}
			if len(f.inbox.got) != 0 {
				t.Fatalf("delivered %+v on a refusal", f.inbox.got)
			}
		})
	}
}

func TestTheLimitIsBytesNotCharacters(t *testing.T) {
	f := newFixture(t)
	f.inbox.out = gateway.Delivered{Session: uuid.New(), Message: uuid.New()}
	if rec := f.do(t, http.MethodPost, f.teamSessions(), sayRequest{Text: strings.Repeat("a", maxSaid), Key: "k", AgentID: &f.agentID}); rec.Code != http.StatusCreated {
		t.Fatalf("exactly 100 KiB: status %d", rec.Code)
	}
	if rec := f.do(t, http.MethodPost, f.teamSessions(), sayRequest{Text: strings.Repeat("é", maxSaid/2+1), Key: "k", AgentID: &f.agentID}); rec.Code != http.StatusBadRequest {
		t.Fatalf("over 100 KiB in two-byte characters: status %d", rec.Code)
	}
}

func TestADeliveryThatFailsIsAServerError(t *testing.T) {
	for name, c := range map[string]struct {
		err    error
		status int
	}{
		"the database":     {errors.New("connection reset"), http.StatusInternalServerError},
		"a deleted team":   {gateway.ErrTeamDeleted, http.StatusNotFound},
		"a deleted sender": {gateway.ErrSenderGone, http.StatusUnauthorized},
		"no dashboard row": {nil, http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.inbox.err = c.err
			if c.err == nil {
				f.store.channels = f.store.channels[:1] // the dashboard's is gone
			}
			if rec := f.do(t, http.MethodPost, f.teamSessions(), sayRequest{Text: "hi", Key: "k", AgentID: &f.agentID}); rec.Code != c.status {
				t.Fatalf("status %d, want %d: %s", rec.Code, c.status, rec.Body)
			}
		})
	}
}

func TestADirectSessionSaysWhoItIsWith(t *testing.T) {
	f := newFixture(t)
	rec := f.get(t, f.session())
	var got session
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.UserID == nil || *got.UserID != f.caller.ID {
		t.Fatalf("user_id %v, want the caller's", got.UserID)
	}

	f.store.sessions[0].Kind = "group"
	rec = f.get(t, f.session())
	if strings.Contains(rec.Body.String(), `"user_id"`) {
		t.Fatalf("a group session names somebody: %s", rec.Body)
	}
}

// A conversation with the builder starts as the builder's: the delivery says
// so, and the gateway makes the session the builder's when it makes it.
func TestAConversationStartedWithTheBuilderIsTheBuilders(t *testing.T) {
	f := newFixture(t)
	f.inbox.out = gateway.Delivered{Session: uuid.New(), Message: uuid.New(), Run: uuid.New()}

	rec := f.do(t, http.MethodPost, f.teamSessions(), sayRequest{Text: "an agent for support", Key: "k1", Builder: true})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if m := f.inbox.got[0]; !m.Session.Builder {
		t.Errorf("delivered %+v, want a session the builder answers", m.Session)
	}

	f.do(t, http.MethodPost, f.teamSessions(), sayRequest{Text: "hello", Key: "k2", AgentID: &f.agentID})
	if m := f.inbox.got[1]; m.Session.Builder || m.Session.Agent == nil || *m.Session.Agent != f.agentID {
		t.Errorf("delivered %+v, want the agent it was started with", m.Session)
	}
}

// Who answers is decided when a conversation starts. A message in one cannot
// change it, and nothing is delivered when it tries.
func TestAMessageCannotMakeAConversationTheBuilders(t *testing.T) {
	f := newFixture(t)
	f.dashboardSession()

	rec := f.do(t, http.MethodPost, f.sessionMessages(), sayRequest{Text: "now you", Key: "k2", Builder: true})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "when a conversation starts") {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if len(f.inbox.got) != 0 {
		t.Errorf("delivered %+v on a refusal", f.inbox.got)
	}
}

// A conversation names who answers it when it starts: the builder or an agent
// of the team, not both, and not one of another team. A message in one
// already begun names neither. Nothing refused is delivered.
func TestAConversationStartsNamingWhoAnswersIt(t *testing.T) {
	other := uuid.New()
	for _, c := range []struct {
		name string
		path func(*fixture) string
		req  func(*fixture) sayRequest
		why  string
	}{
		{"no one", (*fixture).teamSessions, func(*fixture) sayRequest { return sayRequest{Text: "hi", Key: "k"} }, "agent_id is required"},
		{"both", (*fixture).teamSessions, func(f *fixture) sayRequest {
			return sayRequest{Text: "hi", Key: "k", Builder: true, AgentID: &f.agentID}
		}, "exclusive"},
		{"an unknown agent", (*fixture).teamSessions, func(*fixture) sayRequest {
			return sayRequest{Text: "hi", Key: "k", AgentID: &other}
		}, "not an agent of this team"},
		{"another team's agent", (*fixture).teamSessions, func(f *fixture) sayRequest {
			return sayRequest{Text: "hi", Key: "k", AgentID: &f.store.agents[1].ID}
		}, "not an agent of this team"},
		{"an agent named in a message", (*fixture).sessionMessages, func(f *fixture) sayRequest {
			f.dashboardSession()
			return sayRequest{Text: "now you", Key: "k", AgentID: &f.agentID}
		}, "when a conversation starts"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			req := c.req(f)
			rec := f.do(t, http.MethodPost, c.path(f), req)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), c.why) {
				t.Errorf("%d %q; want 400 saying %q", rec.Code, rec.Body, c.why)
			}
			if len(f.inbox.got) != 0 {
				t.Errorf("delivered %d messages, want none", len(f.inbox.got))
			}
		})
	}
}

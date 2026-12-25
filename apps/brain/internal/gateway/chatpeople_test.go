package gateway

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/mention"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// readStore is chats to read, one claim each, and what was kept of them.
type readStore struct {
	due      []db.ClaimChatReadRow
	claims   []db.ClaimChatReadParams
	saved    []db.SaveChatMembersParams
	toName   []string
	named    []db.NameChatPersonParams
	unnamed  []string
	finished []db.FinishChatReadParams
	lacks    []db.ScopesMissingParams
	again    []uuid.UUID // bots whose refused chats are to be read again
	forgot   int
	// forgotAsks is how often the old asks were deleted.
	forgotAsks int
}

func (s *readStore) ClaimChatRead(_ context.Context, arg db.ClaimChatReadParams) (db.ClaimChatReadRow, error) {
	arg.Skip = slices.Clone(arg.Skip)
	s.claims = append(s.claims, arg)
	for i, c := range s.due {
		if !slices.Contains(arg.Skip, c.ChannelID) {
			s.due = slices.Delete(s.due, i, i+1)
			return c, nil
		}
	}
	return db.ClaimChatReadRow{}, pgx.ErrNoRows
}

func (s *readStore) SaveChatMembers(_ context.Context, arg db.SaveChatMembersParams) error {
	s.saved = append(s.saved, arg)
	return nil
}

func (s *readStore) ChatPeopleToName(_ context.Context, arg db.ChatPeopleToNameParams) ([]string, error) {
	return s.toName[:min(len(s.toName), int(arg.MaxRows))], nil
}

func (s *readStore) NameChatPerson(_ context.Context, arg db.NameChatPersonParams) error {
	s.named = append(s.named, arg)
	return nil
}

func (s *readStore) LeaveChatPersonUnnamed(_ context.Context, arg db.LeaveChatPersonUnnamedParams) error {
	s.unnamed = append(s.unnamed, arg.SenderRef)
	return nil
}

func (s *readStore) FinishChatRead(_ context.Context, arg db.FinishChatReadParams) error {
	s.finished = append(s.finished, arg)
	return nil
}

func (s *readStore) ScopesMissing(_ context.Context, arg db.ScopesMissingParams) error {
	s.lacks = append(s.lacks, arg)
	return nil
}

func (s *readStore) WantRefusedChats(_ context.Context, bot uuid.UUID) error {
	s.again = append(s.again, bot)
	return nil
}

func (s *readStore) ForgetLeftPeople(context.Context) (int64, error) { s.forgot++; return 0, nil }

func (s *readStore) ForgetAsks(context.Context) (int64, error) { s.forgotAsks++; return 0, nil }

// source is a platform's answers.
type source struct {
	people   []ChatPerson
	everyone bool
	err      error
	person   func(ref string) (ChatPerson, error)
	// listed is what the list calls the chat, and called what asking says.
	listed string
	called func() (string, error)
}

func (s source) People(context.Context, db.ClaimChatReadRow) (ChatListing, error) {
	return ChatListing{People: s.people, Everyone: s.everyone, Name: s.listed}, s.err
}

func (s source) ChatName(context.Context, db.ClaimChatReadRow) (string, error) {
	if s.called == nil {
		return "", ErrCannot
	}
	return s.called()
}

func (s source) Person(_ context.Context, _ db.ClaimChatReadRow, ref string) (ChatPerson, error) {
	return s.person(ref)
}

func dueChat() db.ClaimChatReadRow {
	return db.ClaimChatReadRow{ID: uuid.New(), ChannelID: uuid.New(), BotID: new(uuid.New())}
}

func TestAChatIsReadAndItsPeopleNamed(t *testing.T) {
	t.Parallel()
	refs := func(n int) (out []string) {
		for i := range n {
			out = append(out, "U"+strconv.Itoa(i))
		}
		return out
	}
	who := func(ref string) (ChatPerson, error) {
		return ChatPerson{Ref: ref, Name: "Raj\n" + ref, Title: "Finance\nlead", Named: true}, nil
	}
	members := []ChatPerson{{Ref: "U0"}, {Ref: "U1"}, {Ref: "U0"}, {Ref: ""}, {Ref: "U2", Gone: true}}
	for name, tc := range map[string]struct {
		from   source
		toName []string
		// want is the read's end: wanted again, after how long, and what was
		// said of everyone (nil: nothing was listed).
		wanted   bool
		wait     time.Duration
		everyone *bool
		named    int
		logged   string
	}{
		"everyone, all named":  {source{people: members, everyone: true, person: who}, refs(2), false, chatReadEvery, new(true), 2, ""},
		"some of them":         {source{people: members, person: who}, refs(2), false, chatReadEvery, new(false), 2, ""},
		"more than a pass":     {source{people: members, everyone: true, person: who}, refs(lookupsPerPass + 1), true, 0, new(true), lookupsPerPass, ""},
		"exactly a pass":       {source{people: members, everyone: true, person: who}, refs(lookupsPerPass), false, chatReadEvery, new(true), lookupsPerPass, ""},
		"a list that names":    {source{people: members, everyone: true, person: func(string) (ChatPerson, error) { return ChatPerson{}, ErrCannot }}, refs(2), false, chatReadEvery, new(true), 0, ""},
		"the platform refuses": {source{err: errors.New("missing_scope")}, refs(2), false, chatReadRetry, nil, 0, "missing_scope"},
		"nobody is no answer":  {source{everyone: true}, refs(2), false, chatReadRetry, nil, 0, "listed nobody"},
		"one not named": {source{people: members, everyone: true, person: func(ref string) (ChatPerson, error) {
			if ref == "U1" {
				return ChatPerson{}, errors.New("no such user")
			}
			return who(ref)
		}}, refs(5), false, chatReadEvery, new(true), 4, "no such user"},
		"naming refused": {source{people: members, everyone: true, person: func(ref string) (ChatPerson, error) {
			if ref != "U0" {
				return ChatPerson{}, errors.New("ratelimited")
			}
			return who(ref)
		}}, refs(9), false, chatReadRetry, new(true), 1, "3 accounts could not be named"},
		"asked too often": {source{people: members, everyone: true, person: func(string) (ChatPerson, error) {
			return ChatPerson{}, ErrRateLimited
		}}, refs(9), false, chatReadRetry, new(true), 0, "too often"},
		"a panic": {source{people: members, person: func(string) (ChatPerson, error) { panic("boom") }}, refs(1), false, chatReadRetry, new(false), 0, "boom"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := &readStore{due: []db.ClaimChatReadRow{dueChat()}, toName: tc.toName}
			id := s.due[0].ID
			var logs bytes.Buffer
			n, err := NewChatReader(s, tc.from, []string{"slack"}, nil, slog.New(slog.NewTextHandler(&logs, nil))).ReadDue(t.Context())
			if err != nil || n != 1 || s.forgot != 1 || s.forgotAsks != 1 {
				t.Fatalf("ReadDue = %d, %v; forgot %d times", n, err, s.forgot)
			}
			end := s.finished[0]
			if end.ID != id || end.Wanted != tc.wanted || end.WaitSeconds != tc.wait.Seconds() {
				t.Errorf("finished %+v, want wanted %t after %s", end, tc.wanted, tc.wait)
			}
			if end.Everyone.Valid != (tc.everyone != nil) || tc.everyone != nil && end.Everyone.Bool != *tc.everyone {
				t.Errorf("everyone = %+v, want %v", end.Everyone, tc.everyone)
			}
			if (len(s.saved) == 1) != (tc.everyone != nil) {
				t.Fatalf("saved %+v", s.saved)
			}
			if len(s.saved) == 1 && (!slices.Equal(s.saved[0].Refs, []string{"U0", "U1"}) || s.saved[0].Everyone != *tc.everyone) {
				t.Errorf("saved %+v, want each account once", s.saved[0])
			}
			if len(s.named) != tc.named {
				t.Errorf("named %d, want %d", len(s.named), tc.named)
			}
			if name == "one not named" && !slices.Equal(s.unnamed, []string{"U1"}) || name == "naming refused" && len(s.unnamed) != lookupFailures || name == "asked too often" && len(s.unnamed) != 0 {
				t.Errorf("left unnamed %v", s.unnamed)
			}
			if tc.named > 0 && (s.named[0].Name != "Raj U0" || s.named[0].Title != "Finance lead") {
				t.Errorf("named %+v, want it on one line", s.named[0])
			}
			if (tc.logged == "") != (logs.Len() == 0) || !strings.Contains(logs.String(), tc.logged) {
				t.Errorf("logged %q, want %q", logs.String(), tc.logged)
			}
		})
	}
}

// A chat's name is kept with who is in it, on one line, from the list where it
// says it. One that cannot be read costs the name alone; and only a read that
// worked, or was refused for want of a scope, changes what is said to be
// missing.
func TestAChatIsNamedAndWhatItsAppLacksIsKept(t *testing.T) {
	t.Parallel()
	in := []ChatPerson{{Ref: "U0"}}
	who := func(string) (ChatPerson, error) { return ChatPerson{Name: "Raj", Named: true}, nil }
	says := func(name string, err error) func() (string, error) {
		return func() (string, error) { return name, err }
	}
	lacks := &MissingScopes{Scopes: []string{"users:read"}, Said: errors.New("missing_scope")}
	for name, tc := range map[string]struct {
		from   source
		notDue bool
		// called is the name kept, "" for none; missing is what the app
		// lacks, nil for as it was.
		called  string
		missing []string
		wait    time.Duration
		logged  string
	}{
		"asked":            {source{people: in, person: who, called: says("#finance", nil)}, false, "#finance", []string{}, chatReadEvery, ""},
		"listed":           {source{people: in, person: who, listed: "Family\nchat", called: says("other", nil)}, false, "Family chat", []string{}, chatReadEvery, ""},
		"very long":        {source{people: in, person: who, listed: strings.Repeat("x", 200)}, false, strings.Repeat("x", chatNameMax), []string{}, chatReadEvery, ""},
		"not due":          {source{people: in, person: who, called: says("#finance", nil)}, true, "", []string{}, chatReadEvery, ""},
		"no way to ask":    {source{people: in, person: who}, false, "", []string{}, chatReadEvery, ""},
		"not told":         {source{people: in, person: who, called: says("", errors.New("not today"))}, false, "", []string{}, chatReadEvery, "not today"},
		"a group message":  {source{err: fmt.Errorf("asking: %w", ErrGroupMessage)}, false, GroupMessage, []string{}, chatReadRetry, "does not say who is in"},
		"the list refused": {source{err: fmt.Errorf("asking: %w", lacks), called: says("#finance", nil)}, false, "", []string{"users:read"}, chatReadRetry, "missing_scope"},
		"naming refused": {source{people: in, called: says("#finance", nil), person: func(string) (ChatPerson, error) {
			return ChatPerson{}, fmt.Errorf("asking: %w", lacks)
		}}, false, "#finance", []string{"users:read"}, chatReadRetry, "missing_scope"},
		"out of reach": {source{err: errors.New("no route")}, false, "", nil, chatReadRetry, "no route"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			chat := dueChat()
			chat.NameDue = !tc.notDue
			s := &readStore{due: []db.ClaimChatReadRow{chat}, toName: []string{"U0", "U1"}}
			var logs bytes.Buffer
			if _, err := NewChatReader(s, tc.from, nil, nil, slog.New(slog.NewTextHandler(&logs, nil))).ReadDue(t.Context()); err != nil {
				t.Fatal(err)
			}
			end := s.finished[0]
			if (end.Name != nil) != (tc.called != "") || end.Name != nil && *end.Name != tc.called {
				t.Errorf("called %v, want %q", end.Name, tc.called)
			}
			if (end.MissingScopes == nil) != (tc.missing == nil) || !slices.Equal(end.MissingScopes, tc.missing) {
				t.Errorf("missing %#v, want %#v", end.MissingScopes, tc.missing)
			}
			// What the app lacks is told to its other chats as it is to this
			// one. That it lacks nothing here says nothing of them: those refused
			// are read again.
			if told := len(tc.missing) > 0; told != (len(s.lacks) == 1) || told && (s.lacks[0].BotID != *chat.BotID || !slices.Equal(s.lacks[0].MissingScopes, tc.missing)) {
				t.Errorf("the bot's other chats were told %+v, want %#v", s.lacks, tc.missing)
			}
			if again := tc.missing != nil && len(tc.missing) == 0; again != slices.Equal(s.again, []uuid.UUID{*chat.BotID}) {
				t.Errorf("chats of %v are read again; want its own %t", s.again, again)
			}
			if end.WaitSeconds != tc.wait.Seconds() || len(s.unnamed) != 0 {
				t.Errorf("read again in %v s, left %v unnamed; want %s and nobody", end.WaitSeconds, s.unnamed, tc.wait)
			}
			if (tc.logged == "") != (logs.Len() == 0) || !strings.Contains(logs.String(), tc.logged) {
				t.Errorf("logged %q, want %q", logs.String(), tc.logged)
			}
		})
	}
}

// A platform that names a chat with who is in it, or not at all, is asked
// nothing more.
func TestAChatIsNamedByItsListAlone(t *testing.T) {
	t.Parallel()
	for _, listed := range []string{"Family", ""} {
		chat := dueChat()
		chat.NameDue = true
		s := &readStore{due: []db.ClaimChatReadRow{chat}}
		from := struct{ PeopleSource }{source{people: []ChatPerson{{Ref: "1"}}, listed: listed}}
		if _, err := NewChatReader(s, from, nil, nil, slog.New(slog.DiscardHandler)).ReadDue(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := s.finished[0]; (got.Name != nil) != (listed != "") || got.Name != nil && *got.Name != listed || got.WaitSeconds != chatReadEvery.Seconds() {
			t.Errorf("listed as %q, finished %+v", listed, got)
		}
	}
}

// One pass reads one chat of a channel, so an account's rate is one chat's;
// and a process that holds no connection reads nothing, rather than every
// channel.
func TestAPassReadsOneChatOfAChannelAndOnlyThoseHeld(t *testing.T) {
	t.Parallel()
	a, b := dueChat(), dueChat()
	again := a
	again.ID = uuid.New()
	s := &readStore{due: []db.ClaimChatReadRow{a, again, b}}
	from := source{people: []ChatPerson{{Ref: "1"}}, person: func(string) (ChatPerson, error) { return ChatPerson{}, ErrCannot }}
	log := slog.New(slog.DiscardHandler)
	if n, err := NewChatReader(s, from, nil, nil, log).ReadDue(t.Context()); err != nil || n != 2 || len(s.due) != 1 {
		t.Errorf("read %d, %v, left %d; want one of each channel", n, err, len(s.due))
	}
	if s.claims[0].Channels != nil {
		t.Errorf("claimed only %v, want any", s.claims[0].Channels)
	}
	if _, err := NewChatReader(s, from, nil, func() []uuid.UUID { return nil }, log).ReadDue(t.Context()); err != nil {
		t.Fatal(err)
	}
	if last := s.claims[len(s.claims)-1]; last.Channels == nil {
		t.Error("holding none claims any channel, want none")
	}
}

// chatty is a provider whose conversations are in chats, and whose threads
// are answered by someone asked without naming anyone.
type chatty struct{ stubProvider }

func (chatty) ChatOf(conversation string) string {
	chat, _, _ := strings.Cut(conversation, ":")
	return chat
}
func (chatty) AnswersUnnamed() {}

func receiving(t *testing.T, p Provider) (*fakeSenders, *fakeSink, *bytes.Buffer, func(Target, Inbound) error) {
	t.Helper()
	reg, err := NewRegistry(p)
	if err != nil {
		t.Fatal(err)
	}
	s, sink, logs := newFakeSenders(), &fakeSink{}, &bytes.Buffer{}
	r := NewReceiver(slog.New(slog.NewTextHandler(logs, nil)), s, reg, sink, nil)
	return s, sink, logs, func(tg Target, in Inbound) error {
		return r.Receive(context.Background(), p, tg, []Inbound{in}, noFiles)
	}
}

func inThread(ref, name string) Inbound {
	in := message(ref, name)
	in.Session = Session{Ref: "C1:1.1", Kind: SessionThread}
	return in
}

// Whoever writes in a chat is known to be there, let in or not, a bot too;
// not in a direct chat, not from before the bot was there, not our own bot,
// and failing to keep it never costs the message.
func TestWhoeverWritesInAChatIsKnownToBeThere(t *testing.T) {
	t.Parallel()
	s, sink, logs, receive := receiving(t, chatty{stubProvider{name: "chat"}})
	s.ours = map[string]bool{"our_bot": true}
	tg := botTarget(AnswersEverywhere, nil)
	s.link(tg.Channel.ID, "u-1", uuid.New())
	ours, other, old := inThread("our_bot", "Scout"), inThread("b-1", "Auditor"), inThread("u-9", "Old")
	ours.Author.IsBot, other.Author.IsBot, old.Historical = true, true, true
	for _, in := range []Inbound{ours, message("u-1", "Direct"), old, inThread("u-1", "Raj\nK"), inThread("stranger", "Tom"), other} {
		if err := receive(tg, in); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	for _, p := range s.seen {
		got = append(got, p.Chat+" "+p.SenderRef+" "+p.Name+" "+strconv.FormatBool(p.IsBot))
	}
	if want := []string{"C1 u-1 Raj K false", "C1 stranger Tom false", "C1 b-1 Auditor true"}; !slices.Equal(got, want) {
		t.Errorf("seen %q, want %q", got, want)
	}
	before := len(sink.delivered())
	s.seeErr = errors.New("conn closed")
	if err := receive(tg, inThread("u-1", "Raj")); err != nil || len(sink.delivered()) != before+1 {
		t.Errorf("Receive = %v, %d delivered; want the message all the same", err, len(sink.delivered()))
	}
	if !strings.Contains(logs.String(), "conn closed") {
		t.Errorf("logged %q", logs.String())
	}
}

// Someone our agent asked in a thread asks its bot with their next message,
// though it names nobody; one that names someone else is for them.
func TestAnAskedPersonsNextMessageAsksTheBot(t *testing.T) {
	t.Parallel()
	bot := inThread("raj", "Raj")
	bot.Author.IsBot = true
	tap := inThread("raj", "Raj")
	tap.Choice = &Choice{Surface: "s", Options: []int{0}}
	group := inThread("raj", "Raj")
	group.Session.Kind = SessionGroup
	priya, us := inThread("raj", "Raj"), inThread("raj", "Raj")
	priya.Mentions, us.Mentions = []Mention{{SenderRef: "u-2"}}, []Mention{{SenderRef: "our_bot", IsUs: true}}
	for name, tc := range map[string]struct {
		p     Provider
		in    Inbound
		asks  map[string]bool
		want  bool
		reads int
	}{
		"asked":                {chatty{stubProvider{name: "chat"}}, inThread("raj", "Raj"), map[string]bool{"raj": true}, true, 1},
		"names someone else":   {chatty{stubProvider{name: "chat"}}, priya, map[string]bool{"raj": true}, false, 1},
		"names us":             {chatty{stubProvider{name: "chat"}}, us, map[string]bool{"raj": true}, true, 1},
		"nobody asked":         {chatty{stubProvider{name: "chat"}}, inThread("raj", "Raj"), nil, false, 1},
		"a bot":                {chatty{stubProvider{name: "chat"}}, bot, map[string]bool{"raj": true}, false, 0},
		"a tap":                {chatty{stubProvider{name: "chat"}}, tap, map[string]bool{"raj": true}, false, 0},
		"a group, no thread":   {chatty{stubProvider{name: "chat"}}, group, map[string]bool{"raj": true}, false, 0},
		"a channel without it": {stubProvider{name: "chat"}, inThread("raj", "Raj"), map[string]bool{"raj": true}, false, 0},
	} {
		s, sink, _, receive := receiving(t, tc.p)
		s.asks = tc.asks
		tg := botTarget(AnswersEverywhere, nil)
		s.link(tg.Channel.ID, "raj", uuid.New())
		if err := receive(tg, tc.in); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got := sink.delivered()[0]
		if got.Asked != tc.want || len(s.askSpent) != tc.reads {
			t.Errorf("%s: asked %t after %d reads, want %t after %d", name, got.Asked, len(s.askSpent), tc.want, tc.reads)
		}
	}

	// A stranger asked by name waits to be let in, as one who asked would;
	// and one whose ask cannot be read is tried again by the platform.
	s, _, _, receive := receiving(t, chatty{stubProvider{name: "chat"}})
	s.asks = map[string]bool{"tom": true}
	tg := botTarget(AnswersEverywhere, nil)
	if err := receive(tg, inThread("tom", "Tom")); err != nil || len(s.recorded) != 1 {
		t.Errorf("queued %d, %v; want the stranger waiting", len(s.recorded), err)
	}
	s.askErr = errors.New("conn closed")
	if err := receive(tg, inThread("tom", "Tom")); err == nil {
		t.Error("a failed read was answered as taken")
	}
}

func TestAnAnswerAsksOnlyWhereTheBotAnswers(t *testing.T) {
	t.Parallel()
	in := inThread("raj", "Raj")
	in.Asked = true
	if !addressed(Answering{Trigger: "@Scout"}, SessionThread, in) {
		t.Error("an answer without the bot's word asks nothing")
	}
	if addressed(Answering{Where: AnswersInDirect}, SessionThread, in) {
		t.Error("an answer asks a bot that answers in direct chats alone")
	}
}

// A name of several words is one mention, the longest that is there, and only
// where a word ends.
func TestANameOfSeveralWordsIsWrittenAsOneMention(t *testing.T) {
	t.Parallel()
	by := map[string]string{"raj": "<R>", "raj kumar": "<RK>", "zoë b.": "<Z>"}
	for text, want := range map[string]string{
		"@Raj Kumar, ok?":        "<RK>, ok?",
		"@raj kumarian and @Raj": "<R> kumarian and <R>",
		"@ZOË B. please":         "<Z> please",
		"@Raj":                   "<R>",
		"`@Raj Kumar`":           "`@Raj Kumar`",
		"a@raj kumar":            "a@raj kumar",
		"@":                      "@",
	} {
		if got := WriteMentions(text, by); got != want {
			t.Errorf("WriteMentions(%q) = %q, want %q", text, got, want)
		}
	}
	for _, names := range [][]string{{"raj", "raj kumar"}, {"raj kumar", "raj"}} {
		if n := longestAt("Raj Kumar, ok?", names); n != len("Raj Kumar") {
			t.Errorf("longestAt with %q takes %d bytes, want the longer name", names, n)
		}
	}
}

// A name two accounts go by is nobody's, however each is known: one who takes
// someone's name redirects nothing. One account found twice is one person, as
// the chat knows them.
func TestTwoAccountsByOneNameAreNobody(t *testing.T) {
	t.Parallel()
	inChat, account := person{ref: "1", mentionRef: "m", here: hereYes}, person{ref: "1", letIn: true, here: hereUnknown}
	if n := thePerson([]person{inChat, account}); n.kind != onePerson || *n.person != inChat {
		t.Errorf("one account = %+v, want them as the chat knows them", n)
	}
	if n := thePerson([]person{inChat, account, {ref: "2", here: hereUnknown}}); n.kind != manyPeople || n.person != nil {
		t.Errorf("two accounts = %+v, want nobody", n)
	}
	// One known not to be there is not meant where another let in is, but a
	// stranger there may have taken their name.
	absent := person{ref: "3", letIn: true}
	if n := thePerson([]person{absent, account}); n.kind != onePerson || n.person.ref != "1" {
		t.Errorf("one here and one not = %+v, want the one here", n)
	}
	if n := thePerson([]person{inChat, absent}); n.kind != manyPeople || n.person != nil {
		t.Errorf("a stranger here and one not = %+v, want nobody", n)
	}
	if n := thePerson([]person{absent}); n.kind != onePerson || n.person.ref != "3" {
		t.Errorf("one not here = %+v, want them, to be said not here", n)
	}
	if n := thePerson(nil); n.kind != nobody {
		t.Errorf("no account = %+v", n)
	}
}

// A name an agent and a person share is, in the text, the agent's when
// hand_to gives both, whichever comes first.
func TestAMarkedNameIsThePersonsInTheTextUnlessTheAgentIsGivenToo(t *testing.T) {
	t.Parallel()
	d := &decider{ho: atHandover{}, channel: uuid.New(), text: "@ledger ok?"}
	agent := target{called: calledBy("ledger"), who: &named{kind: oneAgent, agent: &db.HandoverAgentRow{Name: "agent"}}}
	raj := target{called: calledBy("Ledger (person)"), who: &named{kind: onePerson, person: &person{ref: "raj"}}}
	for _, tc := range []struct {
		hand []target
		want string
	}{{[]target{raj}, "<raj>"}, {[]target{raj, agent}, "<agent>"}, {[]target{agent, raj}, "<agent>"}} {
		got, err := d.writtenAs(t.Context(), tc.hand)
		if err != nil || got["ledger"] != tc.want || got["ledger (person)"] != "<raj>" {
			t.Errorf("%d names: written %v, %v; want %s", len(tc.hand), got, err, tc.want)
		}
	}
}

// atHandover writes a person by their ref and an agent by its name.
type atHandover struct{ DashboardHandover }

func (atHandover) Mention(m OutMention) string {
	if m.Kind == MentionPerson {
		return "<" + m.Ref + ">"
	}
	return "<" + m.Name + ">"
}

// A message whose platform names nobody is named as the chat's list names
// them, its writer and those it mentions; one that has a name keeps it. What
// was seen of the chat stays as the platform said it.
func TestAMessageWithNoNamesIsGivenThem(t *testing.T) {
	t.Parallel()
	s, sink, logs, receive := receiving(t, chatty{stubProvider{name: "chat"}})
	scout := uuid.New()
	s.names = map[string]db.NamesInChatRow{"raj": {Name: "Raj"}, "priya": {Name: "Priya"}, "bot": {Agent: "scout", Name: "Scout App", BotID: &scout}}
	tg := botTarget(AnswersEverywhere, nil)
	s.link(tg.Channel.ID, "raj", uuid.New())
	in := inThread("raj", "")
	in.Text = "<@bot> ask <@priya> and <@who>"
	in.Mentions = append(slices.Repeat([]Mention{{SenderRef: "bot", IsUs: true, Token: "<@bot>", At: true}}, mention.KeptMax+1), []Mention{
		{SenderRef: "priya", Token: "<@priya>", At: true},
		{SenderRef: "who", Token: "<@who>", At: true},
		{SenderRef: "kept", DisplayName: "Kept", Token: "@kept"},
		{SenderRef: "tokenless"},
	}...)
	if err := receive(tg, in); err != nil {
		t.Fatal(err)
	}
	got := sink.delivered()[0]
	if got.Author.DisplayName != "Raj" || inputOf(got) != "@scout ask @Priya and someone" {
		t.Errorf("from %q, read as %q", got.Author.DisplayName, inputOf(got))
	}
	if stored := mention.Encode(kept(got)); mention.Called(stored, scout) != "@scout" || mention.Called(stored, uuid.New()) != "" {
		t.Errorf("kept %s, want the bot it mentions known by it", stored)
	}
	if want := []string{"raj", "bot", "priya", "who", "kept"}; !slices.Equal(s.asked[0].Refs, want) || s.asked[0].Chat != "C1" {
		t.Errorf("asked who %+v are, want %v in C1", s.asked[0], want)
	}
	if s.seen[0].Name != "" {
		t.Errorf("the chat's own name for them became %q, which the platform never said", s.seen[0].Name)
	}
	if in.Mentions[mention.KeptMax+1].DisplayName != "" {
		t.Error("the message given was changed")
	}

	// A number is no name, whoever it is given for, and is not kept as one.
	s.names["priya"] = db.NamesInChatRow{Name: "Ledger"}
	s.agents = []string{"ledger", "scout"}
	const number = "+91 98765 43210"
	in = inThread("raj", number)
	in.Text, in.Mentions = "@p and @q", []Mention{{SenderRef: "priya", DisplayName: number, Token: "@p"}, {SenderRef: "q", DisplayName: number, Token: "@q"}}
	if err := receive(tg, in); err != nil {
		t.Fatal(err)
	}
	if got := sink.delivered()[1]; got.Author.DisplayName != "Raj" || inputOf(got) != "Ledger (person) and someone" || s.seen[1].Name != "" {
		t.Errorf("a number: from %q, read as %q, seen as %q", got.Author.DisplayName, inputOf(got), s.seen[1].Name)
	}
	// So is one the platform names, however the name is spelled; not the
	// channel's own bot, nor the bot the message came through.
	in = inThread("raj", "Raj")
	in.Text = "@1 @2 @3 @4"
	in.Mentions = []Mention{
		{SenderRef: "x", DisplayName: "led\u200bger", Token: "@1"},
		{SenderRef: "bot", DisplayName: "Scout", Token: "@2"},
		{SenderRef: "us", DisplayName: "scout", Token: "@3", IsUs: true},
		{SenderRef: "y", DisplayName: "Ledgers", Token: "@4"},
	}
	for _, agentsErr := range []error{nil, errors.New("agents gone")} {
		s.agentsErr = agentsErr
		if err := receive(tg, in); err != nil {
			t.Fatal(err)
		}
		mark := " (person)"
		if agentsErr != nil {
			mark = ""
		}
		if got, want := inputOf(sink.delivered()[len(sink.delivered())-1]), "led\u200bger"+mark+" Scout you Ledgers"; got != want {
			t.Errorf("agents read %v: read as %q, want %q", agentsErr, got, want)
		}
	}
	// As it is shown: the @ and brackets taken out of a name make it the
	// agent's. And when who is here cannot be read, too, but not the
	// channel's own bot.
	s.nameErr = errors.New("names gone")
	in.Text = "@1 @2 @3 @4 @5"
	in.Mentions = []Mention{
		{SenderRef: "x", DisplayName: "sc@out", Token: "@1"},
		{SenderRef: "y", DisplayName: "@(scout)", Token: "@2"},
		{SenderRef: "z", DisplayName: "raj@acme.test", Token: "@3"},
		{SenderRef: "U0RAJ0001", DisplayName: "U0RAJ0001", Token: "@4"},
		{SenderRef: "bot", DisplayName: "scout", Token: "@5"},
	}
	s.agentsErr = nil
	if err := receive(tg, in); err != nil {
		t.Fatal(err)
	}
	if got := inputOf(sink.delivered()[4]); got != "scout (person) scout (person) someone someone scout" {
		t.Errorf("read as %q", got)
	}
	s.nameErr = nil
	s.agents = append(s.agents, "Reviewer (EU)")
	in.Author.DisplayName = "raj@acme.test"
	in.Mentions = []Mention{{SenderRef: "x", DisplayName: "Reviewer EU", Token: "@1"}}
	if err := receive(tg, in); err != nil {
		t.Fatal(err)
	}
	if got := sink.delivered()[5]; got.Author.DisplayName != "Raj" || !strings.HasPrefix(inputOf(got), "Reviewer EU (person) ") {
		t.Errorf("from %q, read as %q", got.Author.DisplayName, inputOf(got))
	}
	if !strings.Contains(logs.String(), "agents gone") {
		t.Error("a failed read of the agents is not logged")
	}
	s.asked, s.agentsErr = s.asked[:1], nil

	if err := receive(tg, inThread("raj", "Raj K")); err != nil || len(s.asked) != 1 || sink.delivered()[6].Author.DisplayName != "Raj K" {
		t.Errorf("a message with a name: %v, asked %d times, from %q", err, len(s.asked), sink.delivered()[6].Author.DisplayName)
	}
	s.nameErr = errors.New("conn closed")
	if err := receive(tg, inThread("raj", "")); err != nil || len(sink.delivered()) != 8 || !strings.Contains(logs.String(), "conn closed") {
		t.Errorf("Receive = %v, %d delivered; want the message all the same", err, len(sink.delivered()))
	}
}

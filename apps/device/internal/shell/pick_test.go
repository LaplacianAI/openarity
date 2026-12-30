package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers/offer"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// gateway is somebody's own, that hears them and decides, and opens for one key.
type gateway struct {
	*httptest.Server
	m     *mic
	key   atomic.Value
	asked atomic.Int32
	names atomic.Value // what it was told beside the sound
	has   atomic.Value // which models it says that it has
	slow  atomic.Int64 // how long it takes
}

func newGateway(t *testing.T, m *mic) *gateway {
	t.Helper()
	g := &gateway{m: m}
	g.key.Store("a key of 16 letters")
	g.has.Store(`{"data":[{"id":"chat-9"},{"id":"team-whisper-9"},{"id":"small-decision"}]}`)
	g.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != fmt.Sprint("Bearer ", g.key.Load()) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/v1/models" {
			_, _ = io.WriteString(w, g.has.Load().(string)) //nolint:forcetypeassert,errcheck // it is one
			return
		}
		g.asked.Add(1)
		time.Sleep(time.Duration(g.slow.Load()))
		if r.URL.Path != "/v1/audio/transcriptions" {
			_, _ = io.WriteString(w, `{"answers":{"q":{"probabilities":{"the window in front":0.9,"the team's agents":0.1}}}}`)
			return
		}
		f, _, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			return
		}
		sound, _ := io.ReadAll(f)
		g.names.Store(r.FormValue("prompt") + "/" + r.FormValue("language") + "/" + r.FormValue("model"))
		_ = json.NewEncoder(w).Encode(map[string]string{"text": strings.ToUpper(g.m.Hears(sound[44:]))})
	}))
	t.Cleanup(g.Close)
	return g
}

// small is a model on this computer that decides.
type small struct {
	yes   float64
	takes time.Duration
	err   error
}

func (m small) Ask(ctx context.Context, _ understand.Facts, q understand.Question) (map[string]float64, error) {
	select {
	case <-time.After(m.takes):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return map[string]float64{q.Answers[0].Name: m.yes, q.Answers[1].Name: 1 - m.yes}, m.err
}

// mayChoose is an app where they may choose who hears them, in a folder of its own. m is the ear
// of this computer too.
func mayChoose(m *mic, folder string) func(o *Options) {
	return func(o *Options) {
		stays := func(ctx context.Context, _ func(at, of int64, waits error)) error { <-ctx.Done(); return nil }
		o.Who = providers.New(providers.Own{Ear: m, Model: small{yes: .9}}, keys.Of)
		o.Microphone, o.Ear, o.Folder = m, o.Who.Ear(), folder
		o.Models = []Model{{Job: providers.Decides, Name: "qev 0.8B", Size: 811_846_944, Run: stays}, {Job: providers.Hears, Name: "Whisper small", Size: 264_464_607, Run: stays}}
	}
}

func ids(w *Work) (all []string) {
	for _, who := range w.Who {
		all = append(all, who.ID)
	}
	return all
}

func of(now Shows, id string) Who {
	i := slices.IndexFunc(now.Models.Hears.Who, func(w Who) bool { return w.ID == id })
	return now.Models.Hears.Who[i]
}

// went is that a try went so.
func went(is Went) func(Shows) bool {
	return func(now Shows) bool { return now.Models.Try != nil && now.Models.Try.Went == is }
}

// They see who does each job and who else could: those of this computer first, and which
// of the others have a key.
//
//nolint:paralleltest // the key store is the process's
func TestWhoCouldDoTheSmallerJobs(t *testing.T) {
	s := newTeam(t, func(*run) {})
	if err := keys.Give("sarvam", "a key of its own, 3f2a"); err != nil {
		t.Fatal(err)
	}
	a := starts(t, s, mayChoose(&mic{}, t.TempDir()))
	now := a.until("the keys are known", func(now Shows) bool { return now.Models != nil && now.Models.Hears != nil && of(now, "sarvam").Key })
	m := now.Models
	equal(t, "who hears", ids(m.Hears), []string{"here", "sarvam", "deepgram", "elevenlabs", "openai", "groq", "together", "gateway"})
	equal(t, "who decides", ids(&m.Decides), []string{"here", "rules", "typesafe", "ollama", "cloudflare", "gateway"})
	equal(t, "they speak", m.Speaks, []string{"en-IN"})
	if m.Hears.By != "here" || m.Decides.By != "here" || !m.Names || len(m.Languages) != len(speech.Languages) || m.Try != nil {
		t.Errorf("before they choose any it is %+v", m)
	}
	for _, c := range []struct{ got, want Who }{
		{m.Hears.Who[0], Who{ID: "here", Name: "Whisper small", Says: "264 MB", Here: true}},
		{m.Hears.Who[1], Who{ID: "sarvam", Name: "Sarvam AI", Says: "22 Indian languages, also mixed with English", Models: []string{"saaras:v4"}, Key: true, Last: "3f2a"}},
		{m.Hears.Who[7], Who{ID: "gateway", Name: "Your gateway", Says: "LiteLLM, OmniRoute or another address", Wants: "Address", At: true}},
		{m.Decides.Who[1], Who{ID: "rules", Name: "Rules only", Says: "No model. You are asked more often", Here: true}},
		{m.Decides.Who[4], Who{ID: "cloudflare", Name: "Cloudflare", Says: "Clef", Models: []string{"clef"}, Wants: "Account ID"}},
	} {
		if fmt.Sprintf("%+v", c.got) != fmt.Sprintf("%+v", c.want) {
			t.Errorf("shown is %+v, want %+v", c.got, c.want)
		}
	}
	a.does(Does{Do: DoSpeak, Text: "de-DE en-US xx de-DE ta-IN"})
	now = a.until("they speak German", func(now Shows) bool { return now.Models.Speaks[0] == "de-DE" })
	equal(t, "they speak", now.Models.Speaks, []string{"de-DE", "en-US"})
	equal(t, "one for the languages of India comes last but for a gateway", ids(now.Models.Hears), []string{"here", "deepgram", "elevenlabs", "openai", "groq", "together", "sarvam", "gateway"})
	a.does(Does{Do: DoSpeak, Text: "xx"})
	a.does(Does{Do: DoNames})
	if now = a.until("no names go along", func(now Shows) bool { return !now.Models.Names }); now.Models.Speaks[0] != "de-DE" {
		t.Errorf("nobody speaks nothing: %q", now.Models.Speaks)
	}
}

// A model that somebody brings out tomorrow is there tomorrow: whoever has it is asked. It is
// asked again with another key or at another address, and what it said before is gone then.
//
//nolint:paralleltest // the key store is the process's
func TestTheySeeWhichModelsOneHas(t *testing.T) {
	m := &mic{}
	s, g := newTeam(t, func(*run) {}), newGateway(t, m)
	a := starts(t, s, mayChoose(m, t.TempDir()))
	a.does(Does{Do: DoWhere, By: "gateway", Text: g.URL})
	a.does(Does{Do: DoKey, By: "gateway", Key: "a wrong one, 0000"})
	a.does(Does{Do: DoHas, By: "gateway"})
	a.does(Does{Do: DoKey, By: "gateway", Key: "a key of 16 letters"})
	if w := of(a.until("the key is kept", func(now Shows) bool { return of(now, "gateway").Last == "ters" }), "gateway"); len(w.Models)+len(w.Others) != 0 {
		t.Errorf("before it is asked it has %+v", w)
	}
	a.does(Does{Do: DoHas, By: "nobody"})
	a.does(Does{Do: DoHas, By: "gateway"})
	now := a.until("it is known", func(now Shows) bool { return len(of(now, "gateway").Models) > 0 })
	if w := of(now, "gateway"); !slices.Equal(w.Models, []string{"team-whisper-9"}) || !slices.Equal(w.Others, []string{"chat-9", "small-decision"}) {
		t.Errorf("for hearing it has %+v", w)
	}
	if w := now.Models.Decides.Who[len(now.Models.Decides.Who)-1]; !slices.Equal(w.Models, []string{"small-decision"}) || !slices.Equal(w.Others, []string{"chat-9", "team-whisper-9"}) {
		t.Errorf("for deciding it has %+v", w)
	}
	others := func(want ...string) func(Shows) bool {
		return func(now Shows) bool { return slices.Equal(of(now, "gateway").Others, want) }
	}
	a.does(Does{Do: DoKey, By: "gateway", Key: "a key of 16 letters"})
	a.until("what it had for the other key is gone", others())
	g.has.Store(`{"data":[{"id":"brand-new"}]}`)
	a.does(Does{Do: DoHas, By: "gateway"})
	a.until("the new one is there", others("brand-new"))
	a.does(Does{Do: DoTry, For: "hears", By: "gateway", Text: "brand-new", Yes: true})
	a.until("it listens", went(WentListens))
	m.says("|400 open Slack |2000")
	if is := a.until("it heard it", went(WentWell)).Models.Try; is.Title != "OPEN SLACK" || g.names.Load() != "/en/brand-new" {
		t.Errorf("the try is %+v, and it was asked with %v", is, g.names.Load())
	}
	a.does(Does{Do: DoWhere, By: "gateway", Text: "gateway.example.com"})
	a.until("what the other one had is gone", others())
}

// One that takes its time is asked with a key that they change meanwhile, or take away, or at
// an address that is another by then. What comes late of that is nothing any more.
//
//nolint:paralleltest // the key store is the process's
func TestAListThatComesLate(t *testing.T) {
	for name, want := range map[string][]string{"another key": {"of the second"}, "none": nil, "no address": nil} {
		t.Run(name, func(t *testing.T) {
			s := newTeam(t, func(*run) {})
			asked, late := make(chan string, 9), make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				key := r.Header.Get("Authorization")
				asked <- key
				if strings.Contains(key, "first") {
					<-late
					_, _ = io.WriteString(w, `{"data":[{"id":"of the first"}]}`)
					return
				}
				_, _ = io.WriteString(w, `{"data":[{"id":"of the second"}]}`)
			}))
			defer srv.Close()
			a := starts(t, s, mayChoose(&mic{}, t.TempDir()))
			a.does(Does{Do: DoWhere, By: "gateway", Text: srv.URL})
			a.does(Does{Do: DoKey, By: "gateway", Key: "the first key"})
			for range 2 { // they look twice
				a.does(Does{Do: DoHas, By: "gateway"})
				<-asked
			}
			switch name {
			case "another key":
				a.does(Does{Do: DoKey, By: "gateway", Key: "the second key"})
				a.does(Does{Do: DoHas, By: "gateway"})
				a.until("it is there", func(now Shows) bool { return slices.Equal(of(now, "gateway").Others, want) })
			case "none":
				a.does(Does{Do: DoKey, By: "gateway"})
				a.until("it is gone", func(now Shows) bool { return now.Models != nil && !of(now, "gateway").Key })
			default:
				a.does(Does{Do: DoWhere, By: "gateway", Text: ""})
				a.until("it is nowhere", func(now Shows) bool { return now.Models != nil && of(now, "gateway").Where == "" })
			}
			close(late)
			time.Sleep(100 * time.Millisecond)
			a.does(Does{Do: DoNames})
			if w := of(a.until("something else is shown", func(now Shows) bool { return !now.Models.Names }), "gateway"); !slices.Equal(w.Others, want) {
				t.Errorf("then it has %q, want %q", w.Others, want)
			}
		})
	}
}

// They see how much of a model is there, and why one is not. Who does these jobs is theirs to
// choose with no team as well.
//
//nolint:paralleltest // the key store is the process's
func TestHowAModelComesIsSeenThere(t *testing.T) {
	s := newTeam(t, func(*run) {})
	tells, ends := make(chan func(at, of int64, waits error)), make(chan error)
	a := starts(t, s, func(o *Options) {
		mayChoose(&mic{}, "")(o)
		o.Models[1].Run = func(ctx context.Context, told func(at, of int64, waits error)) error {
			select {
			case tells <- told:
				return <-ends
			case <-ctx.Done(): // they chose something, so it is tried again
				return nil
			}
		}
	})
	tell := <-tells
	is := func(want string) func(Shows) bool {
		return func(now Shows) bool { return now.Models != nil && of(now, "here").Says == want }
	}
	tell(120_000_000, 264_464_607, nil)
	a.until("some of it is there", is("120 of 264 MB"))
	a.does(Does{Do: DoPick, For: "hears", By: "deepgram"})
	a.until("nobody hears them meanwhile", says("You can type meanwhile."))
	tell(264_464_607, 264_464_607, nil)
	a.until("all of it is", is("264 MB"))
	a.does(Does{Do: DoPick, For: "hears", By: "elevenlabs"})
	a.until("this one does", says("This Mac hears you meanwhile."))
	ends <- fmt.Errorf("there is not enough room")
	a.until("it did not come", is("It did not come: there is not enough room"))
	a.does(Does{Do: DoPick, For: "hears", By: "deepgram"})
	a.until("nobody hears them meanwhile", says("You can type meanwhile."))
	a.does(Does{Do: DoUnlink})
	if now := a.until("it is signed out", func(now Shows) bool { return now.Linked == nil }); now.Models == nil {
		t.Error("with no team they may choose nobody")
	}
}

// slow is a system that takes a while to say what it is set to.
type slow struct {
	dana
	said atomic.Bool
}

func (s *slow) Locale(context.Context) string {
	time.Sleep(100 * time.Millisecond)
	s.said.Store(true)
	return "ta_IN"
}

// What they chose last is kept, also where they quit right after that.
//
//nolint:paralleltest // the key store is the process's
func TestAnAppIsNotGoneBeforeAChoiceIsKept(t *testing.T) {
	keyring.MockInit()
	on := &slow{}
	t.Cleanup(func() { // after the app's own, which waits for its end
		if !on.said.Load() {
			t.Error("the app is gone, and is still at what they chose")
		}
	})
	starts(t, nil, func(o *Options) {
		mayChoose(&mic{}, "")(o)
		o.System = on
	})
	time.Sleep(20 * time.Millisecond)
}

// Whom they choose hears them from then on, and again once the app is started anew. The key
// is in no file.
//
//nolint:paralleltest // the key store is the process's
func TestTheyChooseWhoHearsThem(t *testing.T) {
	m := &mic{}
	g, folder := newGateway(t, m), t.TempDir()
	g.slow.Store(int64(5 * time.Millisecond)) // or it takes no time that anybody is told
	s := newTeam(t, func(r *run) { r.writes("1", "Nothing.") })
	a := hearing(t, s, m, folder)
	a.does(Does{Do: DoWhere, By: "gateway", Text: " " + g.URL + "/v1/ "})
	a.does(Does{Do: DoKey, By: "gateway", Key: "a key of 16 letters\n"})
	a.does(Does{Do: DoNames})
	a.does(Does{Do: DoPick, For: "hears", By: "gateway", Text: "whisper"})
	now := a.until("it is the gateway", func(now Shows) bool { return now.Models.Hears.By == "gateway" })
	if w := of(now, "gateway"); !w.Key || w.Last != "ters" || w.Where != g.URL+"/v1/" || now.Models.Hears.Model != "whisper" || now.Models.Decides.By != "here" {
		t.Errorf("it is %+v by %+v", now.Models.Hears, w)
	}
	m.says("what is new |2000")
	s.until(t, "it is said", func() bool { return len(s.said) == 1 })
	equal(t, "they hear", s.heard(), []string{"WHAT IS NEW"})
	if told := g.names.Load(); told != "/en/whisper" {
		t.Errorf("it is told %q, want no names", told)
	}
	if ms := a.until("it is told how long that took", func(now Shows) bool { return now.Models.Hears.MS > 0 }).Models.Hears.MS; ms > 2000 {
		t.Errorf("it took %d ms", ms)
	}
	b, err := os.ReadFile(filepath.Join(folder, "choices.json"))
	if err != nil || !strings.Contains(string(b), `"gateway"`) || strings.Contains(string(b), "16 letters") {
		t.Errorf("kept is %s (%v)", b, err)
	}

	next := newTeamWith(t, s, func(*run) {})
	a = hearing(t, next, m, folder)
	a.until("it is the gateway still", func(now Shows) bool { return now.Models.Hears.By == "gateway" && of(now, "gateway").Key })
	m.says("and now |2000")
	next.until(t, "it is said", func() bool { return len(next.said) == 1 })
	equal(t, "they hear", next.heard(), []string{"AND NOW"})
	a.does(Does{Do: DoPick, For: "hears", By: "here"})
	a.until("it is this computer", func(now Shows) bool { return now.Models.Hears.By == "here" })
	m.says("once more |2000")
	next.until(t, "that is said too", func() bool { return len(next.said) == 2 })
	equal(t, "they hear", next.heard(), []string{"AND NOW", "once more"})
	for _, no := range []Does{{Do: DoPick, For: "hears", By: "somebody"}, {Do: DoPick, For: "hears", By: "rules"}, {Do: DoKey, By: "somebody", Key: "k"}, {Do: DoWhere, By: "here", Text: "k"}, {Do: DoPick, For: "nothing", By: "nobody"}, {Do: DoPick, For: "nothing", By: "gateway"}, {Do: DoPick, By: "gateway"}, {Do: DoTry, By: "gateway", Yes: true}} {
		a.does(no)
	}
	a.does(Does{Do: DoNames, Yes: true})
	if now := a.until("names go along", func(now Shows) bool { return now.Models.Names }); now.Models.Hears.By != "here" || now.Models.Decides.By != "here" {
		t.Errorf("what is not there was chosen: %+v", now.Models)
	}
}

// newTeamWith is another team that opens for the same link, with the keys that are kept.
func newTeamWith(t *testing.T, _ *team, works func(*run)) *team {
	t.Helper()
	held := map[string]keys.Secret{}
	for _, p := range providers.All {
		held[p.ID], _ = keys.Of(p.ID)
	}
	s := newTeam(t, works)
	for id, key := range held {
		if key != "" {
			if err := keys.Give(id, key); err != nil {
				t.Fatal(err)
			}
		}
	}
	return s
}

// hearing starts the app with a microphone, in a folder, and unmutes it.
func hearing(t *testing.T, s *team, m *mic, folder string) *app {
	t.Helper()
	a := starts(t, s, mayChoose(m, folder))
	a.until("it is linked", func(now Shows) bool { return now.Linked != nil && now.Models != nil })
	a.does(Does{Do: DoHear, Yes: true})
	a.until("it hears them", func(now Shows) bool { return now.Voice.On })
	m.says("|400")
	return a
}

// Where the one they chose does not do it, this computer does, and they are told so once.
// Once it works again nothing is wrong any more.
//
//nolint:paralleltest // the key store is the process's
func TestThisComputerStepsIn(t *testing.T) {
	m := &mic{}
	g := newGateway(t, m)
	s := newTeam(t, func(*run) {})
	a := hearing(t, s, m, t.TempDir())
	a.does(Does{Do: DoWhere, By: "gateway", Text: g.URL})
	a.does(Does{Do: DoKey, By: "gateway", Key: "another one"})
	a.does(Does{Do: DoPick, For: "hears", By: "gateway", Text: "whisper"})
	a.until("it is the gateway", func(now Shows) bool { return now.Models.Hears.By == "gateway" })
	m.says("what is new |2000")
	now := a.until("they are told", says("This Mac hears you meanwhile."))
	told := now.Talk[slices.IndexFunc(now.Talk, func(e Entry) bool { return e.Do == DoPick })]
	if e := told; e.Of != "hears" || e.Title != "Your gateway does not take this key" || e.Do != DoPick || now.Models.Hears.Why != "Your gateway does not take this key" {
		t.Errorf("they are told %+v, and %+v", e, now.Models.Hears)
	}
	s.until(t, "it is said", func() bool { return len(s.said) == 1 })
	m.says("and now |2000")
	s.until(t, "that is said", func() bool { return len(s.said) == 2 })
	equal(t, "they hear", s.heard(), []string{"what is new", "and now"})
	now = a.until("they are done", func(now Shows) bool { return !talks(now) && !now.Busy })
	if notes := slices.DeleteFunc(slices.Clone(now.Talk), func(e Entry) bool { return e.Kind != Note }); len(notes) != 1 || !reflect.DeepEqual(notes[0], told) {
		t.Errorf("they are told %+v, want what they were told, once", notes)
	}
	g.key.Store("another one")
	m.says("once more |2000")
	a.until("nothing is wrong", func(now Shows) bool { return now.Models.Hears.Why == "" && !says("meanwhile")(now) })
	s.until(t, "that is said", func() bool { return len(s.said) == 3 })
	m.says("at last |2000")
	s.until(t, "it is said by that one", func() bool { return len(s.said) == 4 })
	equal(t, "they hear", s.heard(), []string{"what is new", "and now", "once more", "AT LAST"})
}

// Without its key one does nothing any more, whichever job it had. A gateway may want none.
//
//nolint:paralleltest // the key store is the process's
func TestAKeyIsTakenAway(t *testing.T) {
	s := newTeam(t, func(*run) {})
	a := starts(t, s, mayChoose(&mic{}, t.TempDir()))
	a.does(Does{Do: DoKey, By: "sarvam", Key: "a key of its own, 3f2a"})
	a.does(Does{Do: DoKey, By: "typesafe", Key: "another of its own"})
	a.does(Does{Do: DoPick, For: "hears", By: "sarvam"})
	a.does(Does{Do: DoPick, For: "decides", By: "typesafe"})
	a.until("both are chosen", func(now Shows) bool {
		return now.Models != nil && now.Models.Hears.By == "sarvam" && now.Models.Decides.By == "typesafe"
	})
	a.does(Does{Do: DoKey, By: "sarvam"})
	now := a.until("this computer hears them", func(now Shows) bool { return now.Models.Hears.By == "here" })
	if of(now, "sarvam").Key || now.Models.Decides.By != "typesafe" || now.Models.Hears.Why != "" || len(now.Talk) != 0 {
		t.Errorf("it is %+v, and they are told %q", now.Models, lines(now))
	}
	if key, err := keys.Of("sarvam"); err != nil || key != "" {
		t.Errorf("its key is there still (%v)", err)
	}
	a.does(Does{Do: DoWhere, By: "gateway", Text: "gateway.example.com"})
	a.does(Does{Do: DoKey, By: "gateway", Key: "one that it wants"})
	a.does(Does{Do: DoPick, For: "decides", By: "gateway", Text: "small"})
	a.does(Does{Do: DoKey, By: "gateway"})
	now = a.until("the gateway has none", func(now Shows) bool { return now.Models.Decides.By == "gateway" && !of(now, "gateway").Key })
	if now.Models.Decides.Why != "" {
		t.Errorf("a gateway wants a key: %+v", now.Models.Decides)
	}
	a.does(Does{Do: DoWhere, By: "gateway", Text: "http://gateway.example.com"})
	now = a.until("it is told where one cannot be", func(now Shows) bool { return now.Models.Decides.Why != "" })
	if e := now.Talk[0]; e.Title != "Gateway.example.com has to be https: your key goes to it, and what you say" || e.Text != "This Mac decides meanwhile." {
		t.Errorf("they are told %+v", e)
	}
	keyring.MockInitWithError(fmt.Errorf("it is locked"))
	a.does(Does{Do: DoKey, By: "deepgram", Key: "a key of its own, 3f2a"})
	if now := a.until("they are told that it was not kept", says("Your key was not changed")); of(now, "deepgram").Key {
		t.Error("it is shown as kept")
	}
	keyring.MockInit()
}

// At a try one hears them once. What they say is for that one alone, and the microphone is
// off after it as it was before.
//
//nolint:paralleltest // the key store is the process's
func TestATryOfAnEar(t *testing.T) {
	m := &mic{}
	g := newGateway(t, m)
	s := newTeam(t, func(*run) {})
	a := starts(t, s, mayChoose(m, t.TempDir()))
	a.until("it is linked", func(now Shows) bool { return now.Linked != nil && now.Models != nil })
	a.does(Does{Do: DoWhere, By: "gateway", Text: g.URL})
	a.does(Does{Do: DoKey, By: "gateway", Key: "a key of 16 letters"})
	try := func() {
		a.does(Does{Do: DoTry, For: "hears", By: "gateway", Text: "whisper", Yes: true})
	}
	try()
	if now := a.until("it listens", went(WentListens)); now.Voice.On || *now.Models.Try != (Try{For: "hears", By: "gateway", Model: "whisper", Went: WentListens}) {
		t.Errorf("it is %+v, and hears them otherwise: %v", now.Models.Try, now.Voice.On)
	}
	m.says("|400 open slack |2000")
	now := a.until("it heard them", went(WentWell))
	if is := now.Models.Try; is.Title != "OPEN SLACK" || !strings.HasPrefix(is.Text, "Heard in 0.") || g.names.Load() != "/en/whisper" {
		t.Errorf("it is %+v, told %q", is, g.names.Load())
	}
	if now.Models.Hears.By != "here" || len(s.heard()) != 0 || m.on() {
		t.Errorf("after a try %q hears them, the team was told %q, and the microphone is on: %v", now.Models.Hears.By, s.heard(), m.on())
	}

	g.slow.Store(int64(1100 * time.Millisecond))
	try()
	a.until("it listens", went(WentListens))
	m.says("|400 open slack |2000")
	if is := a.until("it was late", went(WentLate)).Models.Try; is.Title != "OPEN SLACK" || !strings.HasSuffix(is.Text, "Your agents start that much later.") {
		t.Errorf("it is %+v", is)
	}
	g.slow.Store(0)

	try()
	a.until("it listens", went(WentListens))
	a.does(Does{Do: DoHear, Yes: true}) // they would rather talk to their team
	if now := a.until("it hears them", func(now Shows) bool { return now.Voice.On }); now.Models.Try != nil {
		t.Errorf("the try goes on: %+v", now.Models.Try)
	}
	m.says("|400 what is new |2000")
	s.until(t, "it is said", func() bool { return len(s.said) == 1 })
	equal(t, "they hear", s.heard(), []string{"what is new"})
	a.does(Does{Do: DoHear})
	a.until("it is muted", func(now Shows) bool { return !now.Voice.On })

	g.key.Store("another")
	try()
	a.until("it listens", went(WentListens))
	m.says("|400 open slack |2000")
	if is := a.until("it is told why not", went(WentNot)).Models.Try; is.Text != "Your gateway does not take this key." || is.Title != "" {
		t.Errorf("it is %+v", is)
	}
	try()
	a.until("it listens", went(WentListens))
	a.does(Does{Do: DoTry})
	if now := a.until("it is over", func(now Shows) bool { return now.Models.Try == nil }); says("does not take this key")(now) {
		t.Errorf("a try is told of beside it: %q", lines(now))
	}
	for began := time.Now(); m.on(); time.Sleep(time.Millisecond) {
		if time.Since(began) > 5*time.Second {
			t.Fatal("the microphone is on still")
		}
	}
	a.does(Does{Do: DoTry, For: "hears", By: "deepgram", Yes: true})
	if is := a.until("one with no key", went(WentNot)).Models.Try; is.Text != "There is no key for Deepgram." {
		t.Errorf("it is %+v", is)
	}
	m.err = speech.ErrDeaf
	try()
	if is := a.until("the system does not let it", func(now Shows) bool { return went(WentNot)(now) && now.Models.Try.By == "gateway" }).Models.Try; is.Text != "The system does not let it use the microphone." || is.Do != DoMic {
		t.Errorf("it is %+v", is)
	}
}

// Whoever is heard is heard again after a try. Muted meanwhile, signed out, or done with it
// before it began, they are heard by nobody.
//
//nolint:paralleltest // the key store is the process's
func TestATryLeavesItAsItWas(t *testing.T) {
	m := &mic{}
	s := newTeam(t, func(*run) {})
	a := hearing(t, s, m, t.TempDir())
	try := Does{Do: DoTry, For: "hears", By: "here", Yes: true}
	a.does(try)
	a.until("it listens", went(WentListens))
	m.says("|400 open slack |2000")
	a.until("it heard them", went(WentWell))
	a.until("it hears them as before", func(now Shows) bool { return now.Voice.On })
	m.says("|400 what is new |2000")
	s.until(t, "it is said", func() bool { return len(s.said) == 1 })
	equal(t, "they hear", s.heard(), []string{"what is new"})

	ons := m.ons.Load()
	off := func(what string) {
		t.Helper()
		now := a.until("there is no try", func(now Shows) bool { return now.Models.Try == nil && !now.Voice.On })
		for began := time.Now(); m.on(); time.Sleep(time.Millisecond) {
			if time.Since(began) > 5*time.Second {
				t.Fatalf("%s: the microphone is on still, and it shows %+v", what, now.Voice)
			}
		}
	}
	a.does(try)
	a.until("it listens", went(WentListens))
	a.does(Does{Do: DoHear})
	off("they mute it though they were heard before")
	for what, d := range map[string]Does{"they mute it": {Do: DoHear}, "they want something else": {Do: DoTry}} {
		a.does(Does{Do: DoHear})
		a.until("it is muted", func(now Shows) bool { return !now.Voice.On })
		a.does(try)
		a.until("it listens", went(WentListens))
		a.does(d)
		off(what)
	}
	if n := m.ons.Load() - ons; n != 3 {
		t.Errorf("the microphone was on %d times, want for the three tries alone", n)
	}
	for range 20 { // before it began
		a.does(try)
		a.does(Does{Do: DoHear})
	}
	off("they mute it at once")
	a.does(try)
	a.until("it listens", went(WentListens))
	a.does(Does{Do: DoForget})
	off("they sign out")
}

// What they say in letters of their own is no noise, whoever hears it.
//
//nolint:paralleltest // the key store is the process's
func TestTheySpeakTamil(t *testing.T) {
	m := &mic{}
	s := newTeam(t, func(*run) {})
	hearing(t, s, m, t.TempDir())
	m.says("ப்ரியாவுக்கு பதில் சொல்லு |2000")
	s.until(t, "it is said", func() bool { return len(s.said) == 1 })
	equal(t, "they hear", s.heard(), []string{"ப்ரியாவுக்கு பதில் சொல்லு"})
}

// A key is for the one they gave it for: another one is not told it, and they hear why it is
// gone. It stays while they write the address, or write it wrong.
//
//nolint:paralleltest // the key store is the process's
func TestAKeyGoesNowhereElse(t *testing.T) {
	var told atomic.Value
	told.Store("")
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		told.Store(told.Load().(string) + r.Header.Get("Authorization")) //nolint:forcetypeassert,errcheck // it is one
		_, _ = io.WriteString(w, `{"data":[{"id":"new"}],"answers":{"q":{"probabilities":{"the window in front":0.9,"the team's agents":0.1}}}}`)
	}))
	defer other.Close()
	g := newGateway(t, &mic{})
	a := starts(t, newTeam(t, func(*run) {}), mayChoose(&mic{}, t.TempDir()))
	at := func(where string) Who {
		t.Helper()
		a.does(Does{Do: DoWhere, By: "gateway", Text: where})
		return of(a.until("it is there", func(now Shows) bool { return now.Models != nil && of(now, "gateway").Where == where }), "gateway")
	}
	at("https://older.example.com")
	a.does(Does{Do: DoKey, By: "gateway", Key: "an older one"})
	at("")
	a.does(Does{Do: DoKey, By: "gateway", Key: "a key of 16 letters"}) // before anybody knows for whom
	at(g.URL)
	a.does(Does{Do: DoPick, For: "decides", By: "gateway", Text: " small "})
	a.does(Does{Do: DoTry, For: "decides", By: "gateway", Text: "small", Yes: true})
	if now := a.until("it opens", went(WentWell)); now.Models.Decides.Model != "small" {
		t.Errorf("it is chosen as %+v", now.Models.Decides)
	}
	for _, where := range []string{g.URL + "/v1", "", "http://example.com", "https://", g.URL} {
		if !at(where).Key {
			t.Errorf("at %q the key is gone", where)
		}
	}
	for _, where := range []string{"", other.URL} { // also where it was nowhere in between
		if w := at(where); w.Key != (where == "") {
			t.Errorf("at %q the key is there: %v", where, w.Key)
		}
	}
	a.until("they are told", says("It does not go to "+offer.Host(other.URL)+". Paste the one for that."))
	a.does(Does{Do: DoHas, By: "gateway"})
	a.until("it says what it has", func(now Shows) bool { return len(of(now, "gateway").Others) == 1 })
	a.does(Does{Do: DoTry, For: "decides", By: "gateway", Text: "small", Yes: true})
	a.until("it is tried", went(WentWell))
	if is := told.Load(); is != "" {
		t.Errorf("somebody else is told %q", is)
	}
	if key, err := keys.Of("gateway"); err != nil || key != "" {
		t.Errorf("the key is there still (%v)", err)
	}
	if w := at("https://third.example.com"); len(w.Others) != 0 {
		t.Errorf("at a third address it has what the second one had: %q", w.Others)
	}
}

// Where the file with what they chose is gone, nobody knows for whom a gateway's key is: it
// is taken away, and one for a provider that is known stays.
//
//nolint:paralleltest // the key store is the process's
func TestAKeyThatIsForNobody(t *testing.T) {
	s := newTeam(t, func(*run) {})
	for _, by := range []string{"gateway", "sarvam"} {
		if err := keys.Give(by, "a key of its own, 3f2a"); err != nil {
			t.Fatal(err)
		}
	}
	now := starts(t, s, mayChoose(&mic{}, t.TempDir())).until("the keys are known", func(now Shows) bool { return now.Models != nil && of(now, "sarvam").Key })
	if of(now, "gateway").Key {
		t.Error("the gateway's is kept")
	}
	time.Sleep(20 * time.Millisecond)
	if key, err := keys.Of("gateway"); err != nil || key != "" {
		t.Errorf("it is there still (%v)", err)
	}
}

// on is whether the microphone is.
func (m *mic) on() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	select {
	case <-m.off:
		return false
	default:
		return m.off != nil
	}
}

// Whoever says nothing at a try is told so after a while, and the microphone is off then.
func TestATryWithNothingSaid(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		m := &mic{}
		o := Options{System: &dana{}, Hands: desk(), Show: func(Shows) {}}
		mayChoose(m, "")(&o)
		s := New(o)
		ctx, quit := context.WithCancel(t.Context())
		go s.listens(ctx)
		s.pick(ctx, picking{Does{Do: DoTry, For: "hears", By: "here", Yes: true}, ctx})
		is := func() Try {
			synctest.Wait()
			s.mu.Lock()
			defer s.mu.Unlock()
			return *s.now.Models.Try
		}
		if got := is(); got.Went != WentListens || !m.on() {
			t.Errorf("it is %+v", got)
		}
		time.Sleep(tryMost - time.Second)
		if got := is(); got.Went != WentListens {
			t.Errorf("a second before that it is %+v", got)
		}
		time.Sleep(2 * time.Second)
		if got := is(); got.Went != WentNot || got.Text != "It heard nothing. Try again, and say a few words." || m.on() {
			t.Errorf("then it is %+v, and the microphone is on: %v", got, m.on())
		}
		over, end := context.WithCancel(ctx)
		end() // they wanted none any more before the microphone was free
		by, _ := s.o.Who.Once(providers.Chosen{}, s.o.Who.Own())
		if s.hearsOnce(over, by, Try{}); m.ons.Load() != 1 {
			t.Errorf("the microphone was on %d times", m.ons.Load())
		}
		quit()
	})
}

// One that decides is asked something made up, and they are told how long it takes.
func TestATryOfADecision(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		here small
		want Try
	}{
		"it answers":     {small{yes: .5, takes: 230 * time.Millisecond}, Try{Went: WentWell, Title: "It answers", Text: "In 0.2 s."}},
		"at once":        {small{yes: .5}, Try{Went: WentWell, Title: "It answers", Text: "In 0.1 s."}},
		"it is late":     {small{yes: .5, takes: 900 * time.Millisecond}, Try{Went: WentLate, Title: "It answers", Text: "In 0.9 s. What you say does not wait that long, so this Mac decides most of the time."}},
		"it answers not": {small{err: fmt.Errorf("the small model does not answer")}, Try{Went: WentNot, Text: "The small model does not answer."}},
		"it hangs":       {small{takes: time.Hour}, Try{Went: WentNot, Text: "Context deadline exceeded."}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				o := Options{System: &dana{}, Hands: desk(), Show: func(Shows) {}, Called: "Mac"}
				mayChoose(&mic{}, "")(&o)
				o.Who = providers.New(providers.Own{Model: c.here}, keys.Of)
				s := New(o)
				s.pick(t.Context(), picking{Does{Do: DoTry, For: "decides", By: "here", Yes: true}, t.Context()})
				time.Sleep(tryMost)
				synctest.Wait()
				c.want.For, c.want.By = "decides", "here"
				if got := *s.now.Models.Try; got != c.want {
					t.Errorf("it is %+v, want %+v", got, c.want)
				}
			})
		})
	}
}

// Where nobody on this computer hears them and they chose none, they are told to.
//
//nolint:paralleltest // the key store is the process's
func TestNobodyHearsThemYet(t *testing.T) {
	m := &mic{}
	g := newGateway(t, m)
	s := newTeam(t, func(*run) {})
	a := starts(t, s, func(o *Options) {
		o.Who = providers.New(providers.Own{}, keys.Of)
		o.Microphone, o.Ear = m, o.Who.Ear()
	})
	now := a.until("it is linked", func(now Shows) bool { return now.Linked != nil && now.Models != nil })
	if now.Voice.Comes || now.Models.Hears.By != "" || now.Models.Decides.By != "rules" {
		t.Errorf("with nobody here it is %+v, %+v", now.Voice, now.Models)
	}
	a.does(Does{Do: DoHear, Yes: true})
	now = a.until("they are told", says("Nobody hears you yet"))
	a.does(Does{Do: DoHear, Yes: true})
	a.does(Does{Do: DoHear, Yes: true})
	time.Sleep(20 * time.Millisecond)
	if now = a.until("", func(Shows) bool { return true }); len(now.Talk) != 1 || now.Talk[0].Do != DoPick || now.Voice.On {
		t.Errorf("they are told %+v", now.Talk)
	}
	a.does(Does{Do: DoWhere, By: "gateway", Text: g.URL})
	a.does(Does{Do: DoKey, By: "gateway", Key: "another"})
	a.does(Does{Do: DoPick, For: "hears", By: "gateway", Text: "m"})
	a.does(Does{Do: DoPick, For: "decides", By: "gateway", Text: "m"})
	a.until("it is the gateway", func(now Shows) bool { return now.Models.Decides.By == "gateway" })
	a.does(Does{Do: DoHear, Yes: true})
	a.until("it hears them", func(now Shows) bool { return now.Voice.On })
	m.says("|400 what is new |2000")
	a.until("they are told what they can do", says("You can type meanwhile."))
	if _, err := a.o.Who.Model().Ask(t.Context(), nil, understand.Question{}); err == nil {
		t.Error("it decides without its key")
	}
	a.until("they are told what that means", says("You are asked a little more often meanwhile."))
}

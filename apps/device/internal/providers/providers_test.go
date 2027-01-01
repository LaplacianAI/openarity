package providers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers/offer"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// chooses is what is wrong with who hears and who decides, as they choose.
func chooses(s *Set, c Chosen) (hearing, deciding error) {
	not := s.Choose(c)
	return not[Hears], not[Decides]
}

// known says back what it is opened with.
type known struct{ offer.Access }

func (k known) Words(context.Context, []byte, speech.How) (words string, unsure bool, err error) {
	return k.Model + " for " + k.Account + " by " + string(k.Key), false, nil
}

func (k known) Ask(context.Context, understand.Facts, understand.Question) (map[string]float64, error) {
	return map[string]float64{k.Model + " for " + k.Account: 1}, nil
}

func (k known) Say(context.Context, string, string) iter.Seq2[[]byte, error] {
	return offer.Fails(fmt.Errorf("%s by %q", k.Model, k.Voice))
}

func init() { // before any test, as others read the list at the same time
	All = append(All, offer.Provider{
		ID: "known", Name: "Known", Account: "Number",
		Hears:   &offer.Hears{Says: "what it knows", Models: []string{"usual", "other"}, Ear: func(a offer.Access) speech.Ear { return known{a} }},
		Decides: &offer.Decides{Says: "so too", Models: []string{"small"}, Model: func(a offer.Access) understand.Model { return known{a} }},
		Says:    &offer.Says{Models: []string{"says"}, Voice: func(a offer.Access) speech.Voice { return known{a} }, In: func(string, string) bool { return true }},
	})
}

// one is an ear or a model that a test plays.
type one struct {
	says  string
	yes   float64
	takes time.Duration
	err   error
	away  bool // it is not there yet
	asked atomic.Int32
	ended atomic.Int32 // how often nobody waited for it any more
	names []string
	in    []string // the languages
}

func (o *one) There() bool { return !o.away }

func (o *one) does(ctx context.Context) error {
	o.asked.Add(1)
	select {
	case <-time.After(o.takes):
		return o.err
	case <-ctx.Done():
		o.ended.Add(1)
		return ctx.Err()
	}
}

func (o *one) Words(ctx context.Context, _ []byte, how speech.How) (words string, unsure bool, err error) {
	o.names, o.in = how.Names, how.Languages
	if err := o.does(ctx); err != nil {
		return "", false, err
	}
	return o.says, false, nil
}

func (o *one) Ask(ctx context.Context, _ understand.Facts, _ understand.Question) (map[string]float64, error) {
	if err := o.does(ctx); err != nil {
		return nil, err
	}
	return map[string]float64{understand.Yes: o.yes}, nil
}

// set has a far one and one here, with what they are told of.
func set(there, here *one) (*Set, *[]string) {
	told := &[]string{}
	var ear speech.Ear
	var model understand.Model
	if here != nil {
		ear, model = here, here
	}
	s := New(Own{Ear: ear, Model: model}, func(string) (keys.Secret, error) { return "a key", nil })
	s.Told = func(job Job, who string, err error) { *told = append(*told, fmt.Sprint(job, " ", who, ": ", err)) }
	if there != nil {
		s.hears = &far[speech.Ear]{job: Hears, who: "Far away", by: there}
		s.decides = &far[understand.Model]{job: Decides, who: "Far away", by: there}
	}
	return s, told
}

// Every one of the list can do something, is found again, and says what it does.
func TestTheList(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{Here: true, Rules: true, "": true}
	for _, p := range All {
		if seen[p.ID] || p.Name == "" || p.Hears == nil && p.Decides == nil {
			t.Errorf("%+v", p)
		}
		seen[p.ID] = true
		if got, is := Find(p.ID); !is || got.Name != p.Name {
			t.Errorf("%s is found as %+v", p.ID, got)
		}
		if h := p.Hears; h != nil && (h.Says == "" || h.Ear == nil || len(h.Models) == 0 && !p.At) {
			t.Errorf("%s hears as %+v", p.ID, h)
		}
		if d := p.Decides; d != nil && (d.Says == "" || d.Model == nil || len(d.Models) == 0 && !p.At) {
			t.Errorf("%s decides as %+v", p.ID, d)
		}
	}
	if _, is := Find(Here); is {
		t.Error("the one here is somewhere else")
	}
}

// One somewhere else has 2 s. Then the ear on this computer hears them, and they are told
// why, once until that one works again.
func TestTheEarHereStepsIn(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		there, here *one
		want        string
		takes       time.Duration
		told        []string
		fails       bool
	}{
		"it hears them":             {&one{says: "far", takes: time.Second}, &one{says: "here"}, "far", time.Second, nil, false},
		"it does not answer":        {&one{says: "far", takes: time.Minute}, &one{says: "here", takes: 300 * time.Millisecond}, "here", 2300 * time.Millisecond, []string{"hears Far away: context deadline exceeded"}, false},
		"it says no":                {&one{err: &offer.Error{Who: "Far away", Kind: offer.Key}}, &one{says: "here"}, "here", 0, []string{"hears Far away: Far away does not take this key"}, false},
		"there is none here":        {&one{err: &offer.Error{Who: "Far away"}}, nil, "", 0, []string{"hears Far away: Far away does not answer"}, true},
		"the one here is not there": {&one{err: &offer.Error{Who: "Far away"}}, &one{away: true}, "", 0, []string{"hears Far away: Far away does not answer"}, true},
		"nobody chose one":          {nil, &one{says: "here"}, "here", 0, nil, false},
		"there is none at all":      {nil, nil, "", 0, nil, true},
		"nobody said that":          {&one{says: "Thank you for watching!"}, nil, "", 0, nil, false},
		"nor here":                  {nil, &one{says: "Thanks for watching."}, "", 0, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				s, told := set(c.there, c.here)
				ear := s.Ear()
				if far := far1(ear); far != (c.there != nil) {
					t.Errorf("it is somewhere else: %v", far)
				}
				began := time.Now()
				words, _, err := ear.Words(t.Context(), nil, speech.How{Names: []string{"Priya"}})
				if words != c.want || (err != nil) != c.fails || time.Since(began) != c.takes {
					t.Errorf("heard %q, %v after %s, want %q after %s", words, err, time.Since(began), c.want, c.takes)
				}
				_, _, _ = ear.Words(t.Context(), nil, speech.How{})
				time.Sleep(3 * time.Second)
				if !slices.Equal(*told, c.told) {
					t.Errorf("they are told %q, want %q", *told, c.told)
				}
			})
		})
	}
}

// Once one did not answer nobody waits for it: the ear here hears them at once, and one
// question beside that finds out whether it works again. Then it hears them.
func TestNobodyWaitsForOneThatFailed(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		there, here := &one{says: "far", takes: time.Minute}, &one{says: "here", takes: 300 * time.Millisecond}
		s, told := set(there, here)
		hears := func(want string, takes time.Duration, asked int32) {
			t.Helper()
			began, was := time.Now(), there.asked.Load()
			words, _, err := s.Ear().Words(t.Context(), nil, speech.How{})
			if words != want || err != nil || time.Since(began) != takes || there.asked.Load()-was != asked {
				t.Errorf("heard %q (%v) after %s, and it was asked %d times, want %q after %s and %d", words, err, time.Since(began), there.asked.Load()-was, want, takes, asked)
			}
		}
		hears("here", 2300*time.Millisecond, 1)
		hears("here", 300*time.Millisecond, 1)
		hears("here", 300*time.Millisecond, 0) // it is being found out
		time.Sleep(2 * time.Second)
		hears("here", 300*time.Millisecond, 1) // it did not then
		time.Sleep(2 * time.Second)
		synctest.Wait()
		there.takes = 500 * time.Millisecond
		hears("here", 300*time.Millisecond, 1)
		time.Sleep(time.Second)
		synctest.Wait()
		hears("far", 500*time.Millisecond, 1)
		if want := []string{"hears Far away: context deadline exceeded", "hears Far away: <nil>"}; !slices.Equal(*told, want) {
			t.Errorf("they are told %q, want %q", *told, want)
		}
		there.err = errors.New("again")
		hears("here", 800*time.Millisecond, 1)
		if len(*told) != 3 {
			t.Errorf("they are told %q", *told)
		}
	})
}

// Where nobody on this computer hears them, one that failed is asked again itself.
func TestOneThatFailedIsAskedWhereNobodyElseIs(t *testing.T) {
	t.Parallel()
	there := &one{says: "far", err: errors.New("no")}
	s, told := set(there, nil)
	if _, _, err := s.Ear().Words(t.Context(), nil, speech.How{}); err == nil {
		t.Error("it heard something")
	}
	there.err = nil
	if words, _, err := s.Ear().Words(t.Context(), nil, speech.How{}); words != "far" || err != nil || len(*told) != 2 {
		t.Errorf("then it heard %q (%v), and they are told %q", words, err, *told)
	}
}

// Whoever gives up waits for nobody, and that is no fault of the one they chose.
func TestNobodyWaitsForAnEar(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		there, here := &one{takes: time.Minute}, &one{says: "here"}
		s, told := set(there, here)
		ctx, done := context.WithTimeout(t.Context(), time.Second)
		defer done()
		began := time.Now()
		if words, _, err := s.Ear().Words(ctx, nil, speech.How{}); words != "" || !errors.Is(err, context.DeadlineExceeded) || time.Since(began) != time.Second || here.asked.Load() != 0 || len(*told) != 0 {
			t.Errorf("heard %q, %v after %s; told %q", words, err, time.Since(began), *told)
		}
	})
}

// Names of what is on the screen go to one somewhere else only where they let them. The one
// here is told them all the same. Both know what they speak.
func TestWhatAnEarIsTold(t *testing.T) {
	t.Parallel()
	there, here := &one{says: "far"}, &one{says: "here"}
	s, _ := set(there, here)
	s.chosen.Speaks = []string{"en-IN", "ta-IN"}
	how := speech.How{Names: []string{"Priya"}}
	_, _, _ = s.Ear().Words(t.Context(), nil, how)
	if !slices.Equal(there.names, how.Names) {
		t.Errorf("it is told %q", there.names)
	}
	s.chosen.Nameless = true
	_, _, _ = s.Ear().Words(t.Context(), nil, how)
	there.err = errors.New("no")
	_, _, _ = s.Ear().Words(t.Context(), nil, how)
	if len(there.names) != 0 || !slices.Equal(here.names, how.Names) {
		t.Errorf("it is told %q, and the one here %q", there.names, here.names)
	}
	if !slices.Equal(there.in, s.chosen.Speaks) || !slices.Equal(here.in, s.chosen.Speaks) {
		t.Errorf("they speak %q, and to the one here %q", there.in, here.in)
	}
}

// What may not leave this computer is asked of the model here alone, whoever else was chosen.
func TestTheModelHereAlone(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		there, here *one
		rules       bool
		want        float64 // or an error
	}{
		"nobody chose one":          {nil, &one{yes: .1}, false, .1},
		"one far away is chosen":    {&one{yes: .9}, &one{yes: .1}, false, .1},
		"and there is none here":    {&one{yes: .9}, nil, false, -1},
		"the one here is not there": {nil, &one{away: true}, false, -1},
		"the rules decide alone":    {nil, &one{yes: .1}, true, -1},
	} {
		s, _ := set(c.there, c.here)
		if c.rules {
			s.chosen.Decides.By = Rules
		}
		likely, err := s.Here().Ask(t.Context(), nil, understand.Question{})
		if (err != nil) != (c.want < 0) || err == nil && likely[understand.Yes] != c.want {
			t.Errorf("%s: %v, %v, want %v", name, likely, err, c.want)
		}
		if c.there != nil && c.there.asked.Load() != 0 {
			t.Errorf("%s: the one far away is asked", name)
		}
	}
}

// Whoever asks for a small decision waits for little. So the one here is asked as well
// once a third of that is over.
func TestTheModelHereStepsIn(t *testing.T) {
	t.Parallel()
	no := errors.New("no")
	for name, c := range map[string]struct {
		there, here *one
		rules       bool
		want        float64 // or an error
		takes       time.Duration
		asked       int // the one here
	}{
		"it decides":                {&one{yes: .9, takes: 100 * time.Millisecond}, &one{yes: .1}, false, .9, 100 * time.Millisecond, 0},
		"it takes long":             {&one{yes: .9, takes: time.Minute}, &one{yes: .1, takes: 150 * time.Millisecond}, false, .1, 350 * time.Millisecond, 1},
		"it is the first after all": {&one{yes: .9, takes: 300 * time.Millisecond}, &one{yes: .1, takes: 150 * time.Millisecond}, false, .9, 300 * time.Millisecond, 1},
		"it says no":                {&one{err: no}, &one{yes: .1, takes: 150 * time.Millisecond}, false, .1, 150 * time.Millisecond, 1},
		"both do":                   {&one{err: no}, &one{err: no}, false, -1, 0, 1},
		"there is none here":        {&one{err: no}, nil, false, -1, 0, 0},
		"none here, and it is late": {&one{yes: .9, takes: 500 * time.Millisecond}, nil, false, .9, 500 * time.Millisecond, 0},
		"nobody answers":            {&one{takes: time.Minute}, &one{takes: time.Minute}, false, -1, 600 * time.Millisecond, 1},
		"nobody chose one":          {nil, &one{yes: .1}, false, .1, 0, 1},
		"the one here is not there": {nil, &one{away: true}, false, -1, 0, 0},
		"the rules decide alone":    {nil, &one{yes: .1}, true, -1, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				s, told := set(c.there, c.here)
				if c.rules {
					s.chosen.Decides.By = Rules
				}
				ctx, done := context.WithTimeout(t.Context(), 600*time.Millisecond)
				defer done()
				began := time.Now()
				likely, err := s.Model().Ask(ctx, nil, understand.Question{})
				if got := likely[understand.Yes]; (err != nil) != (c.want < 0) || err == nil && got != c.want || time.Since(began) != c.takes {
					t.Errorf("%v, %v after %s, want %v after %s", likely, err, time.Since(began), c.want, c.takes)
				}
				time.Sleep(farMost) // so long one has, whoever waits for it
				synctest.Wait()
				hangs := c.there != nil && c.there.takes == time.Minute
				if c.there != nil && (c.there.ended.Load() > 0) != hangs {
					t.Errorf("it was ended %d times", c.there.ended.Load())
				}
				if late := name == "it is the first after all" || name == "nobody answers"; c.here != nil && (c.here.ended.Load() > 0) != late {
					t.Errorf("the one here was ended %d times", c.here.ended.Load())
				}
				var want []string
				switch {
				case hangs:
					want = []string{"decides Far away: context deadline exceeded"}
				case c.there != nil && c.there.err != nil:
					want = []string{"decides Far away: no"}
				}
				if !slices.Equal(*told, want) {
					t.Errorf("they are told %q, want %q", *told, want)
				}
				if c.here != nil && int(c.here.asked.Load()) != c.asked {
					t.Errorf("the one here was asked %d times, want %d", c.here.asked.Load(), c.asked)
				}
				there := c.there != nil || c.here != nil && !c.here.away && !c.rules
				if got := is(s.Model()); got != there {
					t.Errorf("it is there: %v, want %v", got, there)
				}
				done()
				synctest.Wait()
			})
		})
	}
}

// Whether a model sees was tried on the one they chose. So no other one answers about a picture,
// also where that one is late or says no: words alone would call each place harmless.
func TestOnlyWhoTheyChoseLooksAtAPicture(t *testing.T) {
	t.Parallel()
	no := errors.New("no")
	for name, c := range map[string]struct {
		there *one
		want  float64
		here  int
	}{
		"it is late":       {&one{yes: .9, takes: 500 * time.Millisecond}, .9, 0},
		"it says no":       {&one{err: no}, -1, 0},
		"nobody chose one": {nil, .1, 1},
	} {
		synctest.Test(t, func(t *testing.T) {
			here := &one{yes: .1}
			s, _ := set(c.there, here)
			ctx, done := context.WithTimeout(t.Context(), 600*time.Millisecond)
			defer done()
			likely, err := s.Model().Ask(ctx, nil, understand.Question{Pictures: [][]byte{{1}}})
			if got := likely[understand.Yes]; (err != nil) != (c.want < 0) || err == nil && got != c.want || int(here.asked.Load()) != c.here {
				t.Errorf("%s: %v, %v, and the one here was asked %d times", name, likely, err, here.asked.Load())
			}
			time.Sleep(farMost)
			synctest.Wait()
		})
	}
}

// asked is a gateway that notes each request, and answers all of them.
func asked(t *testing.T) (address string, all *[]string) {
	t.Helper()
	all = &[]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(1 << 20)
		model := ""
		if r.MultipartForm != nil {
			model = r.MultipartForm.Value["model"][0]
		}
		*all = append(*all, r.URL.Path+" "+r.Header.Get("Authorization")+" "+model)
		_, _ = io.WriteString(w, `{"text":"far","answers":{"q":{"noul":0.9}}}`)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, all
}

var kept = map[string]keys.Secret{"gateway": "k1", "sarvam": "k2", "cloudflare": "k3"}

// What they chose holds from then on, with the key that is kept for it.
func TestWhoIsChosen(t *testing.T) {
	t.Parallel()
	at, all := asked(t)
	here := &one{says: "here", yes: .1}
	s := New(Own{Ear: here, Model: here}, func(p string) (keys.Secret, error) { return kept[p], nil })
	hears := func() string { words, _, _ := s.Ear().Words(t.Context(), nil, speech.How{}); return words }
	if hears() != "here" {
		t.Error("before they chose any it is not the one here")
	}
	c := Chosen{Hears: Choice{"gateway", "whisper"}, Decides: Choice{"gateway", "small"}, Where: map[string]string{"gateway": at + "/v1"}, For: map[string]string{"gateway": offer.Host(at)}}
	if hearing, deciding := chooses(s, c); hearing != nil || deciding != nil || hears() != "far" || !reflect.DeepEqual(s.Chosen(), c) {
		t.Errorf("%v, %v; it is %+v", hearing, deciding, s.Chosen())
	}
	if likely, err := s.Model().Ask(t.Context(), nil, understand.Question{YesOrNo: true}); err != nil || likely[understand.Yes] != .9 {
		t.Errorf("%v, %v", likely, err)
	}
	if want := []string{"/v1/audio/transcriptions Bearer k1 whisper", "/v1/systemone Bearer k1 "}; !slices.Equal(*all, want) {
		t.Errorf("asked %q, want %q", *all, want)
	}
	for name, c := range map[string]struct {
		chosen          Chosen
		hearing, decide string // what is wrong
	}{
		"one that has no key":    {Chosen{Hears: Choice{By: "deepgram"}}, "there is no key for Deepgram", ""},
		"one that is nowhere":    {Chosen{Hears: Choice{By: "gateway"}, Where: map[string]string{"gateway": "http://example.com"}}, "example.com has to be https: your key goes to it, and what you say", ""},
		"one that wants more":    {Chosen{Decides: Choice{By: "cloudflare"}}, "", "Cloudflare has to know your Account ID"},
		"one that nobody knows":  {Chosen{Hears: Choice{By: "somebody"}}, "", ""},
		"one that does not hear": {Chosen{Hears: Choice{By: "cloudflare"}, Where: map[string]string{"cloudflare": "me"}}, "", ""},
		"the one here":           {Chosen{Hears: Choice{By: Here}}, "", ""},
	} {
		says := func(err error) string {
			if err == nil {
				return ""
			}
			return err.Error()
		}
		if hearing, deciding := chooses(s, c.chosen); says(hearing) != c.hearing || says(deciding) != c.decide {
			t.Errorf("%s: %v, %v, want %q and %q", name, hearing, deciding, c.hearing, c.decide)
		}
		if got := hears(); got != "here" {
			t.Errorf("%s: heard by %q", name, got)
		}
	}
	if hearing, _ := chooses(s, Chosen{Hears: Choice{By: "sarvam"}}); hearing != nil || !far1(s.Ear()) {
		t.Errorf("%v", hearing)
	}
	s.key = func(string) (keys.Secret, error) { return "", errors.New("it is locked") }
	if hearing, _ := chooses(s, Chosen{Hears: Choice{By: "sarvam"}}); hearing == nil || hearing.Error() != "it is locked" || far1(s.Ear()) {
		t.Errorf("with a key that cannot be read: %v", hearing)
	}
}

// One is opened with all that it needs, and asked for the model they chose or its usual one.
// What they chose is theirs: whoever reads it changes nothing.
func TestWhatOneIsOpenedWith(t *testing.T) {
	t.Parallel()
	s := New(Own{}, func(string) (keys.Secret, error) { return "k", nil })
	c := Chosen{Hears: Choice{By: "known"}, Decides: Choice{By: "known"}, Speaks: []string{"en-IN"}, Where: map[string]string{"known": "42"}, For: map[string]string{"known": "me"}}
	for model, want := range map[string]string{"": "usual for 42 by k", "other": "other for 42 by k"} {
		c.Hears.Model = model
		if hearing, deciding := chooses(s, c); hearing != nil || deciding != nil {
			t.Fatal(hearing, deciding)
		}
		if words, _, err := s.Ear().Words(t.Context(), nil, speech.How{}); words != want || err != nil {
			t.Errorf("it is opened as %q (%v), want %q", words, err, want)
		}
		if likely, err := s.Model().Ask(t.Context(), nil, understand.Question{}); likely["small for 42"] != 1 {
			t.Errorf("to decide it is opened as %v (%v)", likely, err)
		}
	}
	is := s.Chosen()
	is.Speaks[0], is.Where["known"], is.For["known"] = "xx", "xx", "xx"
	c.Speaks[0], c.Where["known"], c.For["known"] = "yy", "yy", "yy"
	if now := s.Chosen(); now.Speaks[0] != "en-IN" || now.Where["known"] != "42" || now.For["known"] != "me" {
		t.Errorf("it is changed from outside: %+v", now)
	}
}

func far1(e speech.Ear) bool { f, is := e.(speech.Far); return is && f.Far() }

// A try is of that one alone. The one here steps in for nobody, unless it is the one that
// is tried.
func TestATryIsOfOneAlone(t *testing.T) {
	t.Parallel()
	here := &one{says: "here", yes: .1}
	s := New(Own{Ear: here, Model: here}, func(p string) (keys.Secret, error) { return kept[p], nil })
	away := Chosen{Hears: Choice{By: "gateway", Model: "m"}, Decides: Choice{By: "gateway", Model: "m"}, Where: map[string]string{"gateway": "http://127.0.0.1:1"}, For: map[string]string{"gateway": "127.0.0.1:1"}}
	one, err := s.Once(away, s.Own())
	if err != nil {
		t.Fatal(err)
	}
	if words, _, err := one.Ear().Words(t.Context(), nil, speech.How{}); err == nil {
		t.Errorf("with nobody there it heard %q", words)
	}
	if likely, err := one.Model().Ask(t.Context(), nil, understand.Question{}); err == nil {
		t.Errorf("with nobody there it said %v", likely)
	}
	if one, err := s.Once(Chosen{}, s.Own()); err != nil {
		t.Error(err)
	} else if words, _, err := one.Ear().Words(t.Context(), nil, speech.How{}); words != "here" || err != nil {
		t.Errorf("the one here heard %q, %v", words, err)
	}
	if _, err := s.Once(Chosen{Decides: Choice{By: "typesafe"}}, s.Own()); err == nil {
		t.Error("one with no key can be tried")
	}
	if far1(s.Ear()) || !reflect.DeepEqual(s.Chosen(), Chosen{}) {
		t.Error("a try changed who hears them")
	}
}

// At a try one has the time that it is given, so that they see how slow it is.
func TestATryWaits(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		slow, _ := set(&one{says: "far", yes: .9, takes: 3 * time.Second}, nil)
		s, err := slow.Once(Chosen{}, slow.Own())
		if err != nil {
			t.Fatal(err)
		}
		s.hears, s.decides = slow.hears, slow.decides
		if words, _, err := s.Ear().Words(t.Context(), nil, speech.How{}); words != "far" || err != nil || s.Took(Hears) != 3*time.Second {
			t.Errorf("heard %q, %v after %s", words, err, s.Took(Hears))
		}
		if _, err := s.Model().Ask(t.Context(), nil, understand.Question{}); err != nil || s.Took(Decides) != 3*time.Second {
			t.Errorf("decided after %s, %v", s.Took(Decides), err)
		}
		short, over := context.WithTimeout(t.Context(), time.Second)
		defer over()
		if _, err := s.Model().Ask(short, nil, understand.Question{}); err == nil {
			t.Error("it decides once nobody waits")
		}
	})
}

// One that decides hangs. They are told of that once, and no decision waits for it a second
// time: the one here makes it at once, or the rules do. It is asked beside that, one question
// at a time, and once it answers again it decides again.
func TestNobodyWaitsForOneThatHangs(t *testing.T) {
	t.Parallel()
	for name, here := range map[string]*one{"with one here": {yes: .1}, "with nobody here": nil} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				there := &one{yes: .9, takes: time.Hour}
				s, told := set(there, here)
				asks := func() (yes float64, took time.Duration) {
					ctx, over := context.WithTimeout(t.Context(), 300*time.Millisecond)
					defer over()
					began := time.Now()
					likely, _ := s.Model().Ask(ctx, nil, understand.Question{})
					return likely[understand.Yes], time.Since(began)
				}
				first := 100 * time.Millisecond
				if here == nil {
					first = 300 * time.Millisecond
				}
				if yes, took := asks(); took != first || here != nil && yes != .1 {
					t.Errorf("at first it is %v after %s", yes, took)
				}
				time.Sleep(farMost)
				synctest.Wait()
				if want := []string{"decides Far away: " + context.DeadlineExceeded.Error()}; !slices.Equal(*told, want) {
					t.Fatalf("they are told %q, want %q", *told, want)
				}
				for range 5 {
					if yes, took := asks(); took != 0 || here != nil && yes != .1 {
						t.Errorf("then it is %v after %s", yes, took)
					}
				}
				synctest.Wait()
				if n := there.asked.Load(); n != 2 {
					t.Errorf("it is asked %d times, want once beside the others", n)
				}
				time.Sleep(farMost)
				synctest.Wait()
				there.takes = 0
				asks()
				synctest.Wait()
				yes, _ := asks()
				if synctest.Wait(); yes != .9 || len(*told) != 2 || (*told)[1] != "decides Far away: <nil>" {
					t.Errorf("once it works again it is %v, and they are told %q", yes, *told)
				}
			})
		})
	}
}

// Whoever they left did not answer in the end. That is nothing about who does the job now.
func TestNobodyIsToldOfOneThatTheyLeft(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s, told := set(&one{takes: time.Second, err: errors.New("no")}, &one{says: "here"})
		go func() { _, _, _ = s.Ear().Words(t.Context(), nil, speech.How{}) }()
		go func() { _, _ = s.Model().Ask(t.Context(), nil, understand.Question{}) }()
		synctest.Wait()
		if not := s.Choose(Chosen{}); not[Hears] != nil || not[Decides] != nil {
			t.Fatal(not)
		}
		time.Sleep(3 * time.Second)
		if synctest.Wait(); len(*told) != 0 {
			t.Errorf("they are told %q", *told)
		}
	})
}

// It is told how long whoever did it was at it: the one here, where that one stepped in.
func TestHowLongItTook(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		there, here := &one{says: "far", yes: .9, takes: 600 * time.Millisecond}, &one{says: "here", yes: .1, takes: 300 * time.Millisecond}
		s, _ := set(there, here)
		took := func(hears, decides time.Duration) {
			t.Helper()
			if a, b := s.Took(Hears), s.Took(Decides); a != hears || b != decides {
				t.Errorf("it took %s and %s, want %s and %s", a, b, hears, decides)
			}
		}
		took(0, 0)
		_, _, _ = s.Ear().Words(t.Context(), nil, speech.How{})
		_, _ = s.Model().Ask(t.Context(), nil, understand.Question{})
		took(600*time.Millisecond, 600*time.Millisecond)
		there.err = errors.New("no")
		_, _, _ = s.Ear().Words(t.Context(), nil, speech.How{})
		_, _ = s.Model().Ask(t.Context(), nil, understand.Question{})
		took(300*time.Millisecond, 300*time.Millisecond)
		here.err = there.err
		_, _, _ = s.Ear().Words(t.Context(), nil, speech.How{})
		_, _ = s.Model().Ask(t.Context(), nil, understand.Question{})
		took(300*time.Millisecond, 300*time.Millisecond) // nobody was
		time.Sleep(farMost)                              // for the question beside the others
	})
}

// What does the job comes first, the newest before the older ones. Nothing is left out but what
// is told to do something else.
func TestWhichModelsAreShown(t *testing.T) {
	t.Parallel()
	has := []offer.Model{
		{Name: "whisper-9", Made: 9},
		{Name: "gpt-9", Made: 8},
		{Name: "known-ear", Made: 1},
		{Name: "gpt-hear-transcribe", Made: 10},
		{Name: "talks", For: offer.Other},
		{Name: "x7", Called: "Sam’s own", For: offer.AVoice},
		{Name: "speaks", For: "says"},
		{Name: "a-tts-1"},
		{Name: "in two\nlines"},
		{Name: strings.Repeat("long", 60)},
		{Name: "an-ear", For: "hears", Made: 2},
		{Name: "a-judge", For: "decides"},
		{Name: ""},
		{Name: "gpt-9"},
		{Name: "@cf/x/clef-3", Made: 3},
		{Name: "last-one"},
		{Name: "first-one"},
	}
	for _, c := range []struct {
		job            Job
		known          []string
		models, others []string
	}{
		{Hears, []string{"usual", "known-ear"}, []string{"usual", "known-ear", "gpt-hear-transcribe", "whisper-9", "an-ear"}, []string{"gpt-9", "@cf/x/clef-3", "a-tts-1", "last-one", "first-one"}},
		{Decides, nil, []string{"@cf/x/clef-3", "a-judge"}, []string{"gpt-hear-transcribe", "whisper-9", "gpt-9", "known-ear", "a-tts-1", "last-one", "first-one"}},
		{Says, []string{"usual"}, []string{"usual", "speaks", "a-tts-1"}, []string{"gpt-hear-transcribe", "whisper-9", "gpt-9", "@cf/x/clef-3", "known-ear", "last-one", "first-one"}},
	} {
		models, others := Models(c.job, c.known, has)
		if !slices.Equal(models, c.models) || !slices.Equal(others, c.others) {
			t.Errorf("%s: %q and %q, want %q and %q", c.job, models, others, c.models, c.others)
		}
	}
	if voices := Speakers(has); len(voices) != 1 || voices[0].Called != "Sam’s own" {
		t.Errorf("its voices are %+v", voices)
	}
	if models, others := Models(Hears, []string{"usual"}, nil); !slices.Equal(models, []string{"usual"}) || others != nil {
		t.Errorf("where one tells nothing: %q and %q", models, others)
	}
	var many []offer.Model
	for i := range 2 * othersMost {
		many = append(many, offer.Model{Name: fmt.Sprint("chat ", i)})
	}
	if _, others := Models(Hears, nil, many); len(others) != othersMost {
		t.Errorf("of very many %d are shown", len(others))
	}
}

// Each is asked for its own models, with what opens it. Of one that does not tell there are none.
func TestWhichModelsOneHas(t *testing.T) {
	t.Parallel()
	var asked atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Store(r.URL.Path + " " + r.Header.Get("Authorization"))
		_, _ = io.WriteString(w, `{"data":[{"id":"new"}]}`)
	}))
	defer srv.Close()
	s := New(Own{}, func(string) (keys.Secret, error) { return "a key", nil })
	c := Chosen{Where: map[string]string{"gateway": srv.URL}, For: map[string]string{"gateway": offer.Host(srv.URL)}}
	has, err := s.Has(t.Context(), c, "gateway")
	if err != nil || len(has) != 1 || has[0].Name != "new" || asked.Load() != "/v1/models Bearer a key" {
		t.Errorf("it has %v, %v, and was asked at %v", has, err, asked.Load())
	}
	c.For["gateway"] = "gateway.example.com"
	if _, err := s.Has(t.Context(), c, "gateway"); err != nil || asked.Load() != "/v1/models " {
		t.Errorf("one that the key is not for is told %q (%v)", asked.Load(), err)
	}
	if has, err := s.Has(t.Context(), Chosen{}, "sarvam"); err != nil || has != nil {
		t.Errorf("one that does not tell has %v, %v", has, err)
	}
	if _, err := s.Has(t.Context(), Chosen{}, "gateway"); !errors.Is(err, offer.ErrAddress) {
		t.Errorf("nobody knows where it is, and it is asked: %v", err)
	}
}

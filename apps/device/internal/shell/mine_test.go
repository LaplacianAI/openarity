package shell

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
	"github.com/LaplacianAI/openarity/apps/device/internal/local"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

var (
	turbo = hub.File{Repo: "ggerganov/whisper.cpp", Name: "ggml-large-v3-turbo-q8_0.bin", Size: 874_188_075, Sum: strings.Repeat("a", 64)}
	tamil = hub.File{Repo: "somebody/whisper-tamil", Name: "ggml-model.bin", Size: 1_519_521_155, Sum: strings.Repeat("b", 64)}
	kev   = hub.File{Repo: "ggml-org/Kev-4B-GGUF", Name: "Kev-4B-Q4_K_M.gguf", Size: 3_033_489_824, Sum: strings.Repeat("c", 64)}
)

// late is an ear that is there after a while.
type late struct {
	speech.Ear
	there atomic.Bool
}

func (l *late) There() bool { return l.there.Load() }

// shelf stands in for Hugging Face and for the disk.
type shelf struct {
	finds map[string]local.Found
	ear   *late            // what a model of theirs hears with
	voice providers.Voices // and what it speaks with

	mu   sync.Mutex
	log  []string
	hold map[string]chan error // what holds up the looking for, or the coming of one
	runs int
	told map[string]func(int64, error)
}

// tells is that so much of one is there.
func (s *shelf) tells(id string, at int64, waits error) {
	s.mu.Lock()
	told := s.told[id]
	s.mu.Unlock()
	if told != nil {
		told(at, waits)
	}
}

func (s *shelf) says(what string, of ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.log = append(s.log, fmt.Sprintf(what, of...))
}

func (s *shelf) waits(ctx context.Context, what string) error {
	s.mu.Lock()
	hold := s.hold[what]
	s.mu.Unlock()
	if hold == nil {
		return nil
	}
	if what == "late" { // which hears nothing of that nobody waits any more
		return <-hold
	}
	select {
	case err := <-hold:
		return err
	case <-ctx.Done():
		time.Sleep(20 * time.Millisecond) // what it is at takes a moment to be over
		s.says("gave up %s", what)
		return ctx.Err()
	}
}

func (s *shelf) Look(ctx context.Context, job providers.Job, text string) (local.Found, error) {
	s.says("look %s %s", job, text)
	if err := s.waits(ctx, text); err != nil {
		return local.Found{}, err
	}
	is, there := s.finds[text]
	if !there {
		return is, hub.ErrNone
	}
	return is, nil
}

func (s *shelf) Get(ctx context.Context, f hub.File, told func(int64, error)) error {
	s.says("get %s", f.ID())
	s.mu.Lock()
	if s.told == nil {
		s.told = map[string]func(int64, error){}
	}
	s.told[f.ID()] = told
	s.mu.Unlock()
	told(f.Size/2, nil)
	return s.waits(ctx, f.ID())
}

func (s *shelf) Tidy(got []hub.File) error {
	names := []string{}
	for _, f := range got {
		names = append(names, f.ID())
	}
	s.says("keep %q", names)
	return nil
}

func (s *shelf) Runs(ctx context.Context, _ providers.Job, f hub.File) (own providers.Own, over <-chan error) {
	ended := make(chan error, 1)
	if s.did("broken "+f.ID()) > 0 {
		close(ended)
		return providers.Own{Ear: &late{}}, ended
	}
	s.mu.Lock()
	s.runs++
	s.mu.Unlock()
	go func() {
		defer close(ended)
		<-ctx.Done()
		time.Sleep(20 * time.Millisecond) // it tidies up
		s.mu.Lock()
		s.runs--
		s.mu.Unlock()
	}()
	own = providers.Own{Model: small{yes: .9}, Voice: s.voice}
	if s.ear != nil {
		own.Ear = s.ear
	}
	return own, ended
}

func (s *shelf) running() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runs
}

func (s *shelf) did(what string) (n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range s.log {
		if l == what {
			n++
		}
	}
	return n
}

func getsModels(m *mic, l *shelf, folder string) func(o *Options) {
	return func(o *Options) {
		mayChoose(m, folder)(o)
		o.Shelf, o.Others = l, []Other{{providers.Hears, "Whisper large v3 turbo", turbo, "mit"}, {providers.Decides, "Kev 4B", kev, "apache-2.0"}}
	}
}

func theirs(now Shows, f hub.File) Who {
	for _, w := range slices.Concat(now.Models.Hears.Who, now.Models.Decides.Who) {
		if w.Of == f.ID() {
			return w
		}
	}
	return Who{}
}

// They look for a model by its name, an address or some words, and are told whether it runs
// here before anything of it comes.
//
//nolint:paralleltest // the key store is the process's
func TestTheyLookForAModel(t *testing.T) {
	l := &shelf{hold: map[string]chan error{"slow": make(chan error), "late": make(chan error)}, finds: map[string]local.Found{
		"tamil":       {File: tamil, Files: []hub.File{tamil, {Repo: tamil.Repo, Name: "ggml-q5.bin", Size: 5e8}}, Licence: "cc-by-nc-4.0", Speech: []string{"ta"}},
		"kev":         {File: kev, Files: []hub.File{kev}, Licence: "apache-2.0"},
		"torch":       {Why: "It has PyTorch files."},
		"tamil words": {Names: []string{"a/b", "c/d"}, With: "tamil"},
		"slow":        {File: turbo},
		"late":        {File: turbo},
	}}
	s := newTeam(t, func(*run) {})
	a := starts(t, s, getsModels(&mic{}, l, ""))
	now := a.until("they may", func(now Shows) bool { return now.Models != nil && now.Models.Hears != nil && now.Models.Shelf })
	if w := now.Models.Hears.Who[1]; !reflect.DeepEqual(w, Who{ID: "here", Of: turbo.ID(), Name: "Whisper large v3 turbo", Says: "874 MB", Page: "https://huggingface.co/ggerganov/whisper.cpp", Licence: "mit", Here: true, Gets: true}) {
		t.Errorf("they are told of %+v", w)
	}
	for _, c := range []struct {
		job, text string
		want      Look
	}{
		{"hears", "tamil", Look{Went: WentWell, Of: tamil.ID(), Does: "hearing, in Tamil", Size: "1.5 GB", Licence: "cc-by-nc-4.0", Home: true, Page: "https://huggingface.co/somebody/whisper-tamil"}},
		{"decides", "kev", Look{Went: WentWell, Of: kev.ID(), Does: "small decisions", Size: "3.0 GB", Licence: "apache-2.0", Page: "https://huggingface.co/ggml-org/Kev-4B-GGUF"}},
		{"hears", "torch", Look{Went: WentNot, Why: "It has PyTorch files."}},
		{"hears", "tamil words", Look{Went: WentWell, With: "tamil"}},
		{"hears", "nothing", Look{Went: WentNot, Unknown: true, Why: "There is no such model on Hugging Face, or it is not public."}},
	} {
		a.does(Does{Do: DoLook, For: c.job, Text: c.text})
		is := *a.until("it was looked for", func(now Shows) bool {
			return now.Models.Look != nil && now.Models.Look.Text == c.text && now.Models.Look.Went != WentOn
		}).Models.Look
		if want := len(l.finds[c.text].Files); len(is.Files) != want || !slices.Equal(is.Names, l.finds[c.text].Names) {
			t.Errorf("%q has %+v and %q", c.text, is.Files, is.Names)
		}
		is.Files, is.Names = nil, nil
		if c.want.For, c.want.Text = c.job, c.text; fmt.Sprint(is) != fmt.Sprint(c.want) {
			t.Errorf("%q is\n%+v, want\n%+v", c.text, is, c.want)
		}
	}
	a.does(Does{Do: DoLook, For: "hears", Text: "slow"})
	a.until("it is looked for", func(now Shows) bool { return now.Models.Look != nil && now.Models.Look.Went == WentOn })
	a.does(Does{Do: DoLook, For: "hears", Text: "torch"})
	a.until("something else is", func(now Shows) bool { return now.Models.Look != nil && now.Models.Look.Went == WentNot })
	a.does(Does{Do: DoLook, For: "hears", Text: "late"})
	a.until("it is looked for", func(now Shows) bool { return now.Models.Look != nil && now.Models.Look.Text == "late" })
	a.does(Does{Do: DoLook, For: "hears", Text: "torch"})
	a.until("something else is again", func(now Shows) bool { return now.Models.Look != nil && now.Models.Look.Went == WentNot })
	l.hold["late"] <- nil
	time.Sleep(50 * time.Millisecond)
	a.mu.Lock()
	if is := a.now.Models.Look; is.Text != "torch" || l.did("gave up slow") != 1 {
		t.Errorf("it is %+v", is)
	}
	a.mu.Unlock()
	a.does(Does{Do: DoLook, For: "hears"})
	a.until("nothing is any more", func(now Shows) bool { return now.Models.Look == nil })
	a.does(Does{Do: DoLook, For: "cooks", Text: "tamil"})
	time.Sleep(50 * time.Millisecond)
	if l.did("look cooks tamil") != 0 {
		t.Error("it looks for a model for no job")
	}
	a.does(Does{Do: DoGet, For: "hears", Text: tamil.ID()}) // which is on show no more
	a.does(Does{Do: DoLook, For: "decides", Text: "kev"})
	a.until("it is found", func(now Shows) bool { return now.Models.Look != nil && now.Models.Look.Went == WentWell })
	a.does(Does{Do: DoGet, For: "hears", Text: tamil.ID()}) // nor is it what they look at
	a.does(Does{Do: DoGet, For: "decides", Text: tamil.ID() + "x"})
	time.Sleep(50 * time.Millisecond)
	if l.did("get "+tamil.ID()) != 0 {
		t.Error("a model comes that they were told nothing of")
	}
}

// A model that they got does its job once all of it is there and they chose it. It is there
// also once this app is started again, and with it gone the one that comes with the app does it.
//
//nolint:paralleltest // the key store is the process's
func TestTheyGetAModel(t *testing.T) {
	l := &shelf{hold: map[string]chan error{turbo.ID(): make(chan error), kev.ID(): make(chan error)}}
	folder := t.TempDir()
	s := newTeam(t, func(*run) {})
	a := starts(t, s, getsModels(&mic{}, l, folder))
	a.until("they may", func(now Shows) bool { return now.Models != nil && now.Models.Hears != nil })
	a.does(Does{Do: DoGet, For: "hears", Text: "somebody/unknown.bin"})
	a.does(Does{Do: DoGet, For: "decides", Text: turbo.ID()}) // which does another job
	a.does(Does{Do: DoGet, For: "hears", Text: turbo.ID()})
	a.does(Does{Do: DoGet, For: "hears", Text: turbo.ID()})
	if w := theirs(a.until("half of it is there", func(now Shows) bool { return theirs(now, turbo).Says == "437 of 874 MB" }), turbo); !w.Comes || w.Gets || w.Failed {
		t.Errorf("on its way it is %+v", w)
	}
	pick := Does{Do: DoPick, For: "hears", By: "here", Text: turbo.ID()}
	a.does(pick)
	a.does(Does{Do: DoTry, For: "hears", By: "here", Text: turbo.ID(), Yes: true})
	a.does(Does{Do: DoSpeak, Text: "ta-IN"}) // which is done after these
	if now := a.until("they speak Tamil", func(now Shows) bool { return now.Models.Speaks[0] == "ta-IN" }); now.Models.Hears.Model != "" || now.Models.Try != nil && now.Models.Try.Went != "" {
		t.Errorf("it hears them before it is there: %+v, %+v", now.Models.Hears, now.Models.Try)
	}
	a.until("it waits for the network", func(now Shows) bool {
		l.tells(turbo.ID(), turbo.Size/2, errors.New("no such host"))
		return theirs(now, turbo).Says == "437 of 874 MB. It goes on once there is internet"
	})
	l.hold[turbo.ID()] <- nil
	a.until("it is there", func(now Shows) bool { return !theirs(now, turbo).Comes })
	a.does(pick)
	now := a.until("it hears them", func(now Shows) bool { return now.Models.Hears.Model == turbo.ID() })
	if now.Models.Hears.By != "here" || theirs(now, turbo).Says != "874 MB" {
		t.Errorf("it is %+v", now.Models.Hears)
	}
	if n := len(slices.DeleteFunc(slices.Clone(now.Models.Hears.Who), func(w Who) bool { return w.Of != turbo.ID() })); n != 1 {
		t.Errorf("it is told of %d times", n)
	}
	if n := l.did("get " + turbo.ID()); n != 1 {
		t.Errorf("it was got %d times", n)
	}
	a.does(Does{Do: DoGet, For: "decides", Text: kev.ID()})
	a.until("the other comes", func(now Shows) bool { return theirs(now, kev).Comes })
	l.hold[kev.ID()] <- errors.New("there is not enough room on the disk")
	if w := theirs(a.until("it does not", func(now Shows) bool { return theirs(now, kev).Failed }), kev); w.Says != "There is not enough room on the disk." || !w.Comes {
		t.Errorf("it is %+v", w)
	}

	l2 := &shelf{}
	b := starts(t, s, getsModels(&mic{}, l2, folder))
	b.until("it hears them again", func(now Shows) bool {
		return now.Models != nil && now.Models.Hears != nil && now.Models.Hears.Model == turbo.ID() && !theirs(now, turbo).Comes && !theirs(now, kev).Comes
	})
	if want := fmt.Sprintf("keep %q", []string{turbo.ID(), kev.ID()}); l2.did(want) != 1 || l2.did("get "+turbo.ID()) != 1 || l2.did("get "+kev.ID()) != 1 {
		l2.mu.Lock()
		defer l2.mu.Unlock()
		t.Errorf("started again it did %q", l2.log)
	}
	b.does(Does{Do: DoDrop, For: "hears", Text: turbo.ID()})
	if now := b.until("it is gone", func(now Shows) bool { return theirs(now, turbo).Gets }); now.Models.Hears.By != "here" || now.Models.Hears.Model != "" {
		t.Errorf("without it %+v hears them", now.Models.Hears)
	}
	for began := time.Now(); l2.did(fmt.Sprintf("keep %q", []string{kev.ID()})) != 1; time.Sleep(time.Millisecond) {
		if time.Since(began) > 5*time.Second {
			t.Fatal("it takes its room still")
		}
	}
	kept, err := os.ReadFile(filepath.Join(folder, "choices.json"))
	if err != nil || strings.Contains(string(kept), "large-v3") || !strings.Contains(string(kept), kev.Name) {
		t.Errorf("it keeps %s, %v", kept, err)
	}
}

// One that is still on its way is taken away too, once nothing more of it is written.
//
//nolint:paralleltest // the key store is the process's
func TestOneOnItsWayIsTakenAway(t *testing.T) {
	l := &shelf{hold: map[string]chan error{turbo.ID(): make(chan error)}}
	a := starts(t, newTeam(t, func(*run) {}), getsModels(&mic{}, l, ""))
	a.until("they may", func(now Shows) bool { return now.Models != nil && now.Models.Hears != nil })
	a.does(Does{Do: DoGet, For: "hears", Text: turbo.ID()})
	a.until("it comes", func(now Shows) bool { return theirs(now, turbo).Comes })
	a.does(Does{Do: DoDrop, For: "hears", Text: turbo.ID()})
	a.until("they may get it again", func(now Shows) bool { return theirs(now, turbo).Gets })
	a.does(Does{Do: DoSpeak, Text: "ta-IN"}) // which is done after that
	a.until("it is gone", func(now Shows) bool { return now.Models.Speaks[0] == "ta-IN" })
	l.mu.Lock()
	defer l.mu.Unlock()
	if want := []string{"keep []", "get " + turbo.ID(), "gave up " + turbo.ID(), "keep []"}; !slices.Equal(l.log, want) {
		t.Errorf("it did %q, want %q", l.log, want)
	}
}

// Where nobody can read what they chose before, what they got is on no list. It is not taken
// away for that.
//
//nolint:paralleltest // the key store is the process's
func TestWhatTheyGotIsNotTakenAwayForNothing(t *testing.T) {
	l, folder := &shelf{}, t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "choices.json"), []byte(`{"apps":`), 0o600); err != nil {
		t.Fatal(err)
	}
	a := starts(t, newTeam(t, func(*run) {}), getsModels(&mic{}, l, folder))
	a.until("they may", func(now Shows) bool { return now.Models != nil && now.Models.Hears != nil })
	a.does(Does{Do: DoSpeak, Text: "ta-IN"})
	a.until("that is over", func(now Shows) bool { return now.Models.Speaks[0] == "ta-IN" })
	if l.did("keep []") != 0 {
		t.Error("all that they got is taken away")
	}
}

// Why the one that they chose does not run stands with that one, and not with the one that comes
// with this app.
func TestOneOfTheirsThatDoesNotRun(t *testing.T) {
	t.Parallel()
	o := Options{System: &dana{}, Hands: desk(), Show: func(Shows) {}}
	getsModels(&mic{}, &shelf{}, "")(&o)
	s := New(o)
	c := providers.Chosen{}.Gets(providers.Hears, turbo, true)
	s.change(func() { s.picks.mine[turbo.ID()] = coming{at: turbo.Size, of: turbo.Size} })
	s.takes(c.With(providers.Hears, providers.Choice{By: providers.Here, Model: turbo.ID()}))
	s.tells(1, coming{why: "it does not start"})
	if w, own := theirs(s.now, turbo), s.now.Models.Hears.Who[0]; !w.Failed || w.Says != "It does not start." || own.Says != "264 MB" {
		t.Errorf("theirs is %+v, and the usual one %+v", w, own)
	}
	s.takes(c)
	if w, own := theirs(s.now, turbo), s.now.Models.Hears.Who[0]; w.Failed || own.Says != "It did not come: it does not start" {
		t.Errorf("with the usual one chosen theirs is %+v, and that one %+v", w, own)
	}
}

// An engine that is tried ends with this app, and has tidied up by then.
//
//nolint:paralleltest // the key store is the process's
func TestAnAppIsNotGoneBeforeATry(t *testing.T) {
	l := &shelf{ear: &late{Ear: &mic{}}}
	t.Cleanup(func() { // after the app's own, which waits for its end
		if n := l.running(); n != 0 {
			t.Errorf("the app is gone, and %d engines are not", n)
		}
	})
	a := starts(t, newTeam(t, func(*run) {}), getsModels(&mic{}, l, ""))
	a.until("they may", func(now Shows) bool { return now.Models != nil && now.Models.Hears != nil })
	a.does(Does{Do: DoGet, For: "hears", Text: turbo.ID()})
	a.until("it is there", func(now Shows) bool {
		return theirs(now, turbo).Of != "" && !theirs(now, turbo).Gets && !theirs(now, turbo).Comes
	})
	a.does(Does{Do: DoTry, For: "hears", By: "here", Text: turbo.ID(), Yes: true})
	for began := time.Now(); l.running() != 1; time.Sleep(time.Millisecond) {
		if time.Since(began) > 5*time.Second {
			t.Fatal("no engine runs for the try")
		}
	}
}

// One of theirs is tried before they choose it, by an engine that runs for that alone.
//
//nolint:paralleltest // the key store is the process's
func TestATryOfTheirs(t *testing.T) {
	m := &mic{}
	l := &shelf{ear: &late{Ear: m}}
	s := newTeam(t, func(*run) {})
	a := starts(t, s, getsModels(m, l, ""))
	a.until("they may", func(now Shows) bool { return now.Models != nil && now.Models.Hears != nil })
	a.does(Does{Do: DoGet, For: "hears", Text: turbo.ID()})
	a.does(Does{Do: DoGet, For: "decides", Text: kev.ID()})
	a.until("both are there", func(now Shows) bool {
		return theirs(now, turbo).Of != "" && !theirs(now, turbo).Gets && !theirs(now, turbo).Comes && !theirs(now, kev).Gets && !theirs(now, kev).Comes
	})
	try := Does{Do: DoTry, For: "hears", By: "here", Text: turbo.ID(), Yes: true}
	a.does(try)
	a.until("it is on its way", went(WentOn))
	time.Sleep(100 * time.Millisecond)
	if m.on() {
		t.Error("the microphone is on before anybody hears")
	}
	l.ear.there.Store(true)
	a.until("it listens", went(WentListens))
	m.says("|400 open slack |2000")
	if is := a.until("it heard them", went(WentWell)).Models.Try; is.Title != "open slack" || is.Model != turbo.ID() {
		t.Errorf("it is %+v", is)
	}
	over := func() {
		t.Helper()
		for began := time.Now(); l.running() != 0; time.Sleep(time.Millisecond) {
			if time.Since(began) > 5*time.Second {
				t.Fatal("its engine runs on after the try")
			}
		}
	}
	over()
	a.does(try)
	a.until("it listens again", went(WentListens))
	a.does(Does{Do: DoTry})
	a.until("they want none any more", func(now Shows) bool { return now.Models.Try == nil })
	over()
	a.does(Does{Do: DoTry, For: "decides", By: "here", Text: kev.ID(), Yes: true})
	if is := a.until("it decides", went(WentWell)).Models.Try; is.Title != "It answers" {
		t.Errorf("it is %+v", is)
	}
	over()
	a.does(Does{Do: DoPick, For: "hears", By: "here", Text: turbo.ID()})
	a.until("it hears them", func(now Shows) bool { return now.Models.Hears.Model == turbo.ID() })
	l.says("broken %s", tamil.ID())
	a.change(func() { a.picks.found[tamil.ID()], a.picks.look = tamil, &Look{For: "hears"} })
	a.does(Does{Do: DoGet, For: "hears", Text: tamil.ID()})
	a.until("another is there", func(now Shows) bool { return theirs(now, tamil).Of != "" && !theirs(now, tamil).Comes })
	a.does(Does{Do: DoTry, For: "hears", By: "here", Text: tamil.ID(), Yes: true})
	if is := a.until("it does not run", went(WentNot)).Models.Try; is.Text != "It stopped by itself." {
		t.Errorf("it is %+v", is)
	}
	a.does(try) // the one that does the job is tried as it is
	a.until("it listens", went(WentListens))
	if l.running() != 0 {
		t.Error("a second one is started")
	}
}

// another is a voice that is not the system's.
type another struct{ there *atomic.Bool }

func (a another) There() bool { return a.there.Load() }

func (another) For(string) string { return "Pocket TTS" }

func (another) Say(_ context.Context, words, _ string) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) { yield([]byte("the model: "+words), nil) }
}

// A voice of theirs is got, tried and chosen as an ear is. It stands beside the voices of the system,
// and nothing has to come for these.
//
//nolint:paralleltest // the key store is the process's
func TestAVoiceOfTheirs(t *testing.T) {
	pocket := hub.File{Repo: "a/pocket", Name: "pocket.gguf", Size: 127_867_968, Sum: strings.Repeat("d", 64)}
	var there atomic.Bool
	system := &aloud{} // and the loudspeaker of both
	l := &shelf{voice: another{&there}}
	a := starts(t, newTeam(t, func(*run) {}), func(o *Options) {
		reads(&mic{}, system, "")(o)
		o.Shelf, o.Others = l, []Other{{providers.Says, "Pocket TTS, Indian English", pocket, "cc-by-4.0"}}
		o.Models = append(o.Models, Model{Job: providers.Says, Run: func(ctx context.Context, _ func(int64, int64, error)) error { <-ctx.Done(); return nil }})
	})
	names := func(now Shows) (all []string) {
		if now.Models != nil && now.Models.Says != nil {
			for _, w := range now.Models.Says.Who {
				if w.Here {
					all = append(all, w.Name)
				}
			}
		}
		return all
	}
	a.until("both are there", func(now Shows) bool {
		return slices.Equal(names(now), []string{"Pocket TTS, Indian English", "Voices of macOS"}) && now.Models.Says.Who[0].Gets
	})
	a.does(Does{Do: DoGet, For: "says", Text: pocket.ID()})
	a.until("it is there", func(now Shows) bool { return !now.Models.Says.Who[0].Gets && !now.Models.Says.Who[0].Comes })
	a.does(Does{Do: DoTry, For: "says", By: "here", Text: pocket.ID(), Yes: true})
	a.until("it starts", went(WentOn))
	time.Sleep(100 * time.Millisecond)
	if got := system.words(); len(got) != 0 {
		t.Errorf("before its model is there they hear %q", got)
	}
	there.Store(true)
	a.until("it speaks", went(WentWell))
	if got := system.words(); len(got) != 1 || !strings.HasPrefix(got[0], "the model: ") {
		t.Errorf("they hear %q", got)
	}
	for began := time.Now(); l.running() != 0; time.Sleep(time.Millisecond) {
		if time.Since(began) > 5*time.Second {
			t.Fatal("its engine runs on after the try")
		}
	}
	a.does(Does{Do: DoPick, For: "says", By: "here", Text: pocket.ID()})
	a.until("it reads out", func(now Shows) bool { return now.Models.Says.Model == pocket.ID() })
}

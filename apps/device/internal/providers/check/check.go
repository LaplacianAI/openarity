// Package check holds every provider to the same, against a pretend server that is asked
// and answers as its own is. Only tests import it.
package check

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/providers/offer"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

const key = "sk-do-not-tell-anyone-3f2a"

// Asked is a request, as a server reads it.
type Asked struct {
	Path   string
	Header http.Header
	Query  url.Values
	Form   url.Values // what stands beside a file
	File   []byte     // that, or the body where it is no form
}

func reads(r *http.Request) Asked {
	body, _ := io.ReadAll(r.Body)
	a := Asked{Path: r.URL.Path, Header: r.Header, Query: r.URL.Query(), Form: url.Values{}, File: body}
	kind, with, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if kind != "multipart/form-data" {
		return a
	}
	for parts := multipart.NewReader(bytes.NewReader(body), with["boundary"]); ; {
		part, err := parts.NextPart()
		if err != nil {
			return a
		}
		is, _ := io.ReadAll(part)
		if part.FileName() != "" {
			a.File = is
		} else {
			a.Form.Add(part.FormName(), string(is))
		}
	}
}

// Server is one that is asked and answers as a provider's own.
type Server struct {
	Provider offer.Provider
	At       string // what comes after its host in Access.Address: "/v1"
	Path     string // where it is asked then
	Header   string // the header that has the key, as "Authorization: Bearer "
	Account  string
	// Sound is what of a request is the sound, and Names what are the names in it.
	Sound func(a Asked) []byte
	Names func(a Asked) []string
	// Says is its answer with some words, or with how likely a yes is.
	Says    func(words string) string
	Decides func(yes float64) string
	// Speaks answers with some sound, a part after the other: it gives each to put, which has
	// it go out. Whole is that it can only give all of it at once.
	Speaks func(w http.ResponseWriter, parts [][]byte, put func([]byte))
	Whole  bool
	// Text is what of a request is to be said, and Named the voice that is to say it, if one is
	// named there. Loose is that a model may have a voice of its own, which it takes with none.
	Text, Named func(a Asked) string
	Loose       bool
	// Before answers what is asked before that, and is whether it did.
	Before func(w http.ResponseWriter, r *http.Request) bool
	// Least is what a model is told beside the sound that refuses all that only helps, sorted.
	Least []string
	// Lists is where it is asked which models it has, Listed its answer, and Has what that is.
	Lists, Listed string
	Has           []offer.Model
}

// run has a server answer as answers says, and gives what opens it.
func (s Server) run(t *testing.T, answers http.HandlerFunc) offer.Access {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Before == nil || !s.Before(w, r) {
			answers(w, r)
		}
	}))
	t.Cleanup(func() { _ = srv.Config.Close() }) // its own Close drops the connections of the tests beside it as well
	return offer.Access{Key: key, Account: s.Account, Model: "a-model", Address: srv.URL + s.At}
}

// wrong is what a server says where it does not do what it is asked, and what that is.
var wrong = []struct {
	name, says string
	status     int
	want       offer.Kind
}{
	{"the key", "", 401, offer.Key},
	{"the key, said with another", "", 403, offer.Key},
	{"no credit", "", 402, offer.Credit},
	{"no credit, said with another", `{"error":{"code":"insufficient_quota"}}`, 429, offer.Credit},
	{"no credit, said with a third", `{"detail":{"status":"quota_exceeded"}}`, 401, offer.Credit},
	{"too many at once", `{"error":"rate limit"}`, 429, offer.Busy},
	{"too much to do", "", 529, offer.Busy},
	{"too long", "", 413, offer.Long},
	{"it is broken", "billing", 500, offer.Away},
	{"it does not know the model", "", 404, offer.Refused},
	{"it wants something else", "", 422, offer.Refused},
	{"it wants something else, said with another", "", 400, offer.Refused},
	{"it does not like it", "", 418, offer.Away},
	{"a page in its place", "<html>Sign in to this network", 200, offer.Away},
	{"nothing", "{}", 200, offer.Away},
	{"half of it", `{"tex`, 200, offer.Away},
}

// goes holds one to what goes for all of them, whatever it does.
func (s Server) goes(t *testing.T, does func(ctx context.Context, a offer.Access) error) {
	t.Run("its key is in its header alone", func(t *testing.T) {
		t.Parallel()
		var asked Asked
		var all string
		a := s.run(t, func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			all = r.URL.String() + string(body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			asked = reads(r)
			w.WriteHeader(http.StatusTeapot)
			_, _ = io.WriteString(w, "you gave me "+key)
		})
		err := does(t.Context(), a)
		name, before, _ := strings.Cut(s.Header, ": ")
		if got := asked.Header.Get(name); got != before+key {
			t.Errorf("%s is %q", name, got)
		}
		if strings.Contains(all, key) || err == nil || strings.Contains(err.Error(), key) || strings.Contains(fmt.Sprintf("%v %+v %#v", a, a, a), key) {
			t.Errorf("it stands elsewhere too: %v", err)
		}
		if asked.Path != s.Path {
			t.Errorf("asked at %s, want %s", asked.Path, s.Path)
		}
	})
	for _, c := range wrong {
		t.Run("what goes wrong/"+c.name, func(t *testing.T) {
			t.Parallel()
			a := s.run(t, func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				w.WriteHeader(c.status)
				_, _ = io.WriteString(w, c.says)
			})
			err, is := does(t.Context(), a), new(offer.Error)
			if !errors.As(err, &is) || is.Kind != c.want || is.Who != s.Provider.Name || !strings.Contains(err.Error(), s.Provider.Name) {
				t.Errorf("%v, want kind %d of %s", err, c.want, s.Provider.Name)
			}
		})
	}
	t.Run("nobody is there", func(t *testing.T) {
		t.Parallel()
		a := s.run(t, nil)
		a.Address = "http://127.0.0.1:1" + s.At
		if err, is := does(t.Context(), a), new(offer.Error); !errors.As(err, &is) || is.Kind != offer.Away {
			t.Errorf("%v", err)
		}
	})
	t.Run("it is not led on", func(t *testing.T) {
		t.Parallel()
		other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("somebody else was told") }))
		t.Cleanup(other.Close)
		a := s.run(t, http.RedirectHandler(other.URL, http.StatusTemporaryRedirect).ServeHTTP)
		if err, is := does(t.Context(), a), new(offer.Error); !errors.As(err, &is) || is.Kind != offer.Away {
			t.Errorf("%v", err)
		}
	})
	t.Run("it ends at once", func(t *testing.T) {
		t.Parallel()
		asked, ended := make(chan bool), make(chan bool)
		a := s.run(t, func(_ http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			close(asked)
			<-r.Context().Done()
			close(ended)
		})
		ctx, stop := context.WithCancel(t.Context())
		over := make(chan error, 1)
		go func() { over <- does(ctx, a) }()
		<-asked
		began := time.Now()
		stop()
		if err := <-over; !errors.Is(err, context.Canceled) || time.Since(began) > time.Second {
			t.Errorf("%v after %s", err, time.Since(began))
		}
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
			t.Error("it is asked still")
		}
	})
}

// Ear holds one that hears to what goes for all.
func Ear(t *testing.T, s Server) {
	t.Helper()
	sound := make([]byte, 2*speech.Rate)
	for i := range sound {
		sound[i] = byte(i % 251)
	}
	english := speech.How{Languages: []string{"en-IN"}}
	s.goes(t, func(ctx context.Context, a offer.Access) error {
		words, _, err := s.Provider.Hears.Ear(a).Words(ctx, sound, english)
		if err != nil && words != "" {
			t.Errorf("with an error it heard %q", words)
		}
		return err
	})
	hear := func(t *testing.T, says string, how speech.How) (string, bool, Asked) {
		t.Helper()
		var asked Asked
		a := s.run(t, func(w http.ResponseWriter, r *http.Request) {
			asked = reads(r)
			_, _ = io.WriteString(w, s.Says(says))
		})
		words, unsure, err := s.Provider.Hears.Ear(a).Words(t.Context(), sound, how)
		if err != nil {
			t.Fatal(err)
		}
		return words, unsure, asked
	}
	t.Run("it hears", func(t *testing.T) {
		t.Parallel()
		words, unsure, asked := hear(t, " Reply to Priya. ", english)
		if words != "Reply to Priya." || unsure {
			t.Errorf("heard %q, unsure %v", words, unsure)
		}
		if !bytes.Equal(s.Sound(asked), sound) {
			t.Errorf("it is given %d bytes of sound, want %d", len(s.Sound(asked)), len(sound))
		}
		if names := s.Names(asked); len(names) != 0 {
			t.Errorf("it is told %q, and nobody said that it may be", names)
		}
		if ear, is := s.Provider.Hears.Ear(offer.Access{}).(speech.Far); !is || !ear.Far() {
			t.Error("it would be asked all the time")
		}
	})
	t.Run("silence", func(t *testing.T) {
		t.Parallel()
		if words, _, _ := hear(t, "", english); words != "" {
			t.Errorf("heard %q", words)
		}
	})
	t.Run("names", func(t *testing.T) {
		t.Parallel()
		how := english
		how.Names = []string{"Priya Nair", "Quarterly numbers", " ", "one\nand another", strings.Repeat("far too long ", 20)}
		_, _, asked := hear(t, "Hello.", how)
		if got := s.Names(asked); !slices.Equal(got, []string{"Priya Nair", "Quarterly numbers"}) {
			t.Errorf("it is told %q", got)
		}
		how.Names = nil
		for i := range 200 {
			how.Names = append(how.Names, fmt.Sprintf("Name %d", i))
		}
		_, _, asked = hear(t, "Hello.", how)
		if got := s.Names(asked); len(got) < 20 || len(got) > 50 || got[0] != "Name 0" {
			t.Errorf("it is told %d names, from %q on", len(got), got[:min(1, len(got))])
		}
	})
}

// refuses has a server refuse a request with a status, but one that no is not true of. It gives
// those that it was asked, and what opens it.
func (s Server) refuses(t *testing.T, status int, no func(a Asked) bool, says string) (offer.Access, *[]Asked) {
	t.Helper()
	var all []Asked
	return s.run(t, func(w http.ResponseWriter, r *http.Request) {
		a := reads(r)
		if all = append(all, a); no(a) {
			w.WriteHeader(status)
			return
		}
		_, _ = io.WriteString(w, says)
	}), &all
}

// Plain holds one that hears to this: a model that nobody here knows may refuse what helps
// others. Then it is asked for the least, and so from then on.
func Plain(t *testing.T, s Server) {
	t.Helper()
	how := speech.How{Languages: []string{"en-IN"}, Names: []string{"Priya Nair"}}
	fields := func(a Asked) []string {
		return slices.Sorted(maps.Keys(maps.Collect(func(yield func(string, []string) bool) {
			maps.All(a.Form)(yield)
			maps.All(a.Query)(yield)
		})))
	}
	a, asked := s.refuses(t, http.StatusBadRequest, func(a Asked) bool { return len(s.Names(a)) > 0 }, s.Says("Hello."))
	ear := s.Provider.Hears.Ear(a)
	for i := range 3 {
		words, _, err := ear.Words(t.Context(), make([]byte, speech.Rate), how)
		if err != nil || words != "Hello." {
			t.Fatalf("time %d it heard %q, %v", i, words, err)
		}
	}
	if len(*asked) != 4 || len(s.Names((*asked)[0])) != 1 {
		t.Fatalf("it is asked %d times, want once more than it hears: %+v", len(*asked), *asked)
	}
	for _, a := range (*asked)[1:] {
		if !slices.Equal(fields(a), s.Least) || !strings.Contains(fmt.Sprint(a.Form, a.Query), "a-model") || len(s.Sound(a)) != speech.Rate {
			t.Errorf("then it is asked with %v %v", a.Form, a.Query)
		}
	}
	for _, c := range []struct{ status, times int }{{http.StatusBadRequest, 2}, {http.StatusInternalServerError, 1}} {
		a, asked = s.refuses(t, c.status, func(Asked) bool { return true }, "")
		_, _, err := s.Provider.Hears.Ear(a).Words(t.Context(), make([]byte, speech.Rate), how)
		if is := new(offer.Error); !errors.As(err, &is) || strings.Contains(err.Error(), "that model") != (c.times == 2) || len(*asked) != c.times {
			t.Errorf("one that says %d to all is asked %d times, and it is said that %v", c.status, len(*asked), err)
		}
	}
}

// Has holds one that says which models it has to what goes for all.
func Has(t *testing.T, s Server) {
	t.Helper()
	s.Path = s.Lists
	s.goes(t, func(ctx context.Context, a offer.Access) error {
		_, err := s.Provider.Has(ctx, a)
		return err
	})
	t.Run("which it has", func(t *testing.T) {
		t.Parallel()
		a := s.run(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				t.Errorf("it is asked by %s", r.Method)
			}
			_, _ = io.WriteString(w, s.Listed)
		})
		if got, err := s.Provider.Has(t.Context(), a); err != nil || !slices.Equal(got, s.Has) {
			t.Errorf("it has %+v, want %+v (%v)", got, s.Has, err)
		}
	})
}

// Model holds one that decides to what goes for all.
func Model(t *testing.T, s Server) {
	t.Helper()
	state := understand.Facts{{Name: "heard", Is: "x"}}
	q := understand.Question{Text: "Is it?", YesOrNo: true, Answers: understand.Facts{{Name: understand.Yes, Is: "yes"}, {Name: understand.No, Is: "no"}}}
	s.goes(t, func(ctx context.Context, a offer.Access) error {
		_, err := s.Provider.Decides.Model(a).Ask(ctx, state, q)
		return err
	})
	t.Run("it decides", func(t *testing.T) {
		t.Parallel()
		var asked Asked
		a := s.run(t, func(w http.ResponseWriter, r *http.Request) {
			asked = reads(r)
			_, _ = io.WriteString(w, s.Decides(.25))
		})
		likely, err := s.Provider.Decides.Model(a).Ask(t.Context(), state, q)
		if err != nil || likely[understand.Yes] != .25 || likely[understand.No] != .75 {
			t.Errorf("%v, %v", likely, err)
		}
		if want := `{"model":"a-model","state":{"heard":"x"},"questions":{"q":{"type":"noul","instructions":"Is it?","criteria":{"true":"yes","false":"no"}}}}`; string(asked.File) != want {
			t.Errorf("asked with %s, want %s", asked.File, want)
		}
	})
}

// Voice holds one that speaks to what goes for all.
func Voice(t *testing.T, s Server) {
	t.Helper()
	say := func(ctx context.Context, a offer.Access) (sound []byte, first time.Duration, err error) {
		began := time.Now()
		for piece, err := range s.Provider.Says.Voice(a).Say(ctx, "Friday works.", "en-IN") {
			if err != nil {
				return sound, first, err
			}
			if first == 0 {
				first = time.Since(began)
			}
			sound = append(sound, piece...)
		}
		return sound, first, nil
	}
	s.goes(t, func(ctx context.Context, a offer.Access) error {
		sound, _, err := say(ctx, a)
		if err != nil && len(sound) > 0 {
			t.Errorf("with an error it said something: %d bytes", len(sound))
		}
		return err
	})
	parts := make([][]byte, 3)
	for i := range parts {
		parts[i] = bytes.Repeat([]byte{byte(i + 1), 0}, speech.Says/5) // a fifth of a second
	}
	t.Run("it speaks", func(t *testing.T) {
		t.Parallel()
		var asked Asked
		last := make(chan struct{})
		a := s.run(t, func(w http.ResponseWriter, r *http.Request) {
			asked = reads(r)
			n := 0
			s.Speaks(w, parts, func(b []byte) {
				if n++; n == len(parts) && !s.Whole { // the last is made once the first is heard
					select {
					case <-last:
					case <-time.After(5 * time.Second):
						t.Error("nobody hears the first before the last is made")
					}
				}
				_, _ = w.Write(b)
				_ = http.NewResponseController(w).Flush()
			})
		})
		var sound []byte
		for piece, err := range s.Provider.Says.Voice(a).Say(t.Context(), "Friday works.", "en-IN") {
			if err != nil {
				t.Fatal(err)
			}
			if len(sound) == 0 {
				close(last)
			}
			sound = append(sound, piece...)
		}
		if !bytes.Equal(sound, slices.Concat(parts...)) {
			t.Errorf("it says %d bytes, want %d", len(sound), 3*len(parts[0]))
		}
		if got := s.Text(asked); got != "Friday works." {
			t.Errorf("it is to say %q", got)
		}
	})
	t.Run("it says nothing", func(t *testing.T) {
		t.Parallel()
		a := s.run(t, func(w http.ResponseWriter, r *http.Request) {
			reads(r)
			s.Speaks(w, [][]byte{nil}, func(b []byte) { _, _ = w.Write(b) })
		})
		if sound, _, err := say(t.Context(), a); len(sound) > 0 || !errors.As(err, new(*offer.Error)) {
			t.Errorf("nobody is told that it says nothing: %d bytes, %v", len(sound), err)
		}
	})
	t.Run("nobody wants the rest", func(t *testing.T) {
		t.Parallel()
		a := s.run(t, func(w http.ResponseWriter, r *http.Request) {
			reads(r)
			s.Speaks(w, parts, func(b []byte) { _, _ = w.Write(b) })
		})
		for _, err := range s.Provider.Says.Voice(a).Say(t.Context(), "Friday works.", "en-IN") {
			if err != nil {
				t.Error(err)
			}
			break
		}
	})
	t.Run("the voice they chose", func(t *testing.T) {
		t.Parallel()
		var asked Asked
		a := s.run(t, func(_ http.ResponseWriter, r *http.Request) { asked = reads(r) })
		a.Voice = "of-their-own"
		for range s.Provider.Says.Voice(a).Say(t.Context(), "Friday works.", "en-IN") { //nolint:errcheck,revive // it is asked by then
		}
		if got := s.Named(asked); !s.Provider.Says.Voiced && got != a.Voice {
			t.Errorf("%q says it", got)
		}
	})
	t.Run("a model with other voices", func(t *testing.T) {
		t.Parallel()
		if !s.Loose {
			return
		}
		asked, no := 0, true
		v := s.Provider.Says.Voice(s.run(t, func(w http.ResponseWriter, r *http.Request) {
			if asked++; s.Named(reads(r)) != "" || no {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			s.Speaks(w, parts, func(b []byte) { _, _ = w.Write(b) })
		}))
		say := func() (n int, err error) {
			for piece, err := range v.Say(t.Context(), "Friday works.", "en-IN") {
				if err != nil {
					return n, err
				}
				n += len(piece)
			}
			return n, nil
		}
		if n, err := say(); n != 0 || err == nil || asked != 2 {
			t.Errorf("one that takes neither says %d bytes, %v, and is asked %d times", n, err, asked)
		}
		no = false
		for i := range 3 {
			if n, err := say(); n != 3*len(parts[0]) || err != nil {
				t.Errorf("time %d it says %d bytes, %v", i, n, err)
			}
		}
		if asked != 2+4 {
			t.Errorf("it is asked %d times, want once more than it speaks", asked-2)
		}
	})
	t.Run("its languages", func(t *testing.T) {
		t.Parallel()
		if len(s.Provider.Says.Models) == 0 {
			return // whatever theirs has
		}
		if !s.Provider.Says.Voiced && !s.Provider.Says.In("a-model", "xx-XX") {
			t.Error("a model that nobody knows is not tried")
		}
		if !s.Provider.Says.In(s.Provider.Says.Models[0], "en-IN") || s.Provider.Says.In(s.Provider.Says.Models[0], "xx-XX") {
			t.Error("it has a voice for nobody's language, or none for English")
		}
	})
}

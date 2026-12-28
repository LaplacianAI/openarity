// Package check holds every provider to the same, against a pretend server that is asked
// and answers as its own is. Only tests import it.
package check

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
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
}

// run has a server answer as answers says, and gives what opens it.
func (s Server) run(t *testing.T, answers http.HandlerFunc) offer.Access {
	t.Helper()
	srv := httptest.NewServer(answers)
	t.Cleanup(srv.Close)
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
	{"it is not there", "", 404, offer.Away},
	{"it wants something else", "", 422, offer.Away},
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

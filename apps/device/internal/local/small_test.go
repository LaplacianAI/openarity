package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// Nobody waits for the small model: until it runs it answers nothing, at once. It is over
// with the app, and its engine with it.
func TestASmallModelRunsOnceItIsHere(t *testing.T) {
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	sum := "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" // of abc
	of := hub.File{Name: "m.gguf", Sum: sum, Size: 3}
	s := &Small{Kept: &Kept{Folder: t.TempDir(), Engine: self, Guard: []string{self, "guard"}}}
	if err := os.WriteFile(filepath.Join(s.Folder, "ba7816bf8f01-m.gguf"), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	q := understand.Question{Text: "which?", Answers: understand.Facts{{Name: "a", Is: "one"}, {Name: "b", Is: "two"}}}
	if _, err := s.Ask(t.Context(), nil, q); !errors.Is(err, errNotThere) || s.There() {
		t.Errorf("before it runs: %v, and it is there: %v", err, s.There())
	}
	ctx, end := context.WithCancel(t.Context())
	defer end()
	over := make(chan error, 1)
	go func() {
		over <- s.Run(ctx, of, func(at int64, waits error) {
			if at != of.Size || waits != nil {
				t.Errorf("of what is there already %d bytes are said to be (%v)", at, waits)
			}
		})
	}()
	for began := time.Now(); !s.There(); time.Sleep(5 * time.Millisecond) {
		if time.Since(began) > 20*time.Second {
			t.Fatal("it is never there")
		}
	}
	if got, err := s.Ask(t.Context(), nil, q); err != nil || got["a"] != 0.9 {
		t.Fatalf("it answers %v, %v", got, err)
	}
	socket := s.by.Load().socket
	end()
	select {
	case err := <-over:
		if err != nil {
			t.Errorf("it ends with %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("it goes on without its app")
	}
	if _, err := os.Stat(socket); err == nil {
		t.Error("its engine left something behind")
	}
	if _, err := s.Ask(t.Context(), nil, q); !errors.Is(err, errNotThere) || s.There() { // and nobody waits for it
		t.Errorf("after it: %v, and it is there: %v", err, s.There())
	}
}

// The part that sees comes after the model, which decides by words until then and is asked nothing
// about a picture. Once it is here the model is started anew with it.
func TestASmallModelGetsItsEyes(t *testing.T) { //nolint:paralleltest // it changes which model has any
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	sum := "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" // of abc
	of, see := hub.File{Name: "m.gguf", Sum: sum, Size: 3}, hub.File{Repo: "a/b", Name: "eyes.gguf", Sum: sum, Size: 3}
	defer delete(eyes, sum)
	s := &Small{Kept: &Kept{Folder: t.TempDir(), Engine: self, Guard: []string{self, "guard"}}}
	if err := os.WriteFile(of.In(s.Folder), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	q := understand.Question{Text: "which?", Answers: understand.Facts{{Name: "a", Is: "one"}}, Pictures: [][]byte{[]byte("p")}}
	for _, here := range []bool{false, true} {
		eyes[sum] = see
		if !here { // no disk has room for it, so nobody is asked for it
			eyes[sum] = hub.File{Repo: see.Repo, Name: see.Name, Sum: sum, Size: 1 << 60}
		} else {
			if err := os.WriteFile(see.In(s.Folder), []byte("abc"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		ctx, end := context.WithCancel(t.Context())
		over := make(chan error, 1)
		go func() { over <- s.Run(ctx, of, func(int64, error) {}) }()
		for began := time.Now(); !s.There(); time.Sleep(5 * time.Millisecond) {
			if time.Since(began) > 20*time.Second {
				t.Fatal("it is never there")
			}
		}
		if _, err := s.Ask(t.Context(), nil, q); (err == nil) != here || !here && !errors.Is(err, errNoEyes) {
			t.Errorf("with its eyes here: %v, it says %v", here, err)
		}
		if has := slices.Contains(s.by.Load().command, "--mmproj"); has != here {
			t.Errorf("with its eyes here: %v, it is started with them: %v", here, has)
		}
		end()
		if err := <-over; err != nil {
			t.Error(err)
		}
	}
}

// A part that sees and that its engine cannot run takes nothing away: the model decides by words.
func TestASmallModelRunsWithoutEyesThatFail(t *testing.T) { //nolint:paralleltest // it changes which model has any
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	sum := "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" // of abc
	of, see := hub.File{Name: "m.gguf", Sum: sum, Size: 3}, hub.File{Repo: "a/b", Name: "broken.gguf", Sum: sum, Size: 3}
	eyes[sum] = see
	defer delete(eyes, sum)
	s := &Small{Kept: &Kept{Folder: t.TempDir(), Engine: self, Guard: []string{self, "guard"}}}
	for _, f := range []hub.File{of, see} {
		if err := os.WriteFile(f.In(s.Folder), []byte("abc"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, end := context.WithCancel(t.Context())
	over := make(chan error, 1)
	go func() { over <- s.Run(ctx, of, func(int64, error) {}) }()
	for began := time.Now(); !s.There(); time.Sleep(5 * time.Millisecond) {
		if time.Since(began) > 30*time.Second {
			t.Fatal("it is never there")
		}
	}
	q := understand.Question{Text: "which?", Answers: understand.Facts{{Name: "a", Is: "one"}}}
	if _, err := s.Ask(t.Context(), nil, q); err != nil {
		t.Error(err)
	}
	q.Pictures = [][]byte{[]byte("p")}
	if _, err := s.Ask(t.Context(), nil, q); !errors.Is(err, errNoEyes) {
		t.Errorf("asked about a picture: %v", err)
	}
	end()
	if err := <-over; err != nil {
		t.Error(err)
	}
}

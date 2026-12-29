package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
	s := &Small{&Kept{Folder: t.TempDir(), Engine: self, Guard: []string{self, "guard"}}}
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

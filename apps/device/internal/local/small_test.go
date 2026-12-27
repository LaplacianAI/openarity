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
	s := &Small{Of: hub.File{Name: "m.gguf", Sum: "0123456789abcdef", Size: 3}, Folder: t.TempDir(), Engine: self, Guard: []string{self, "guard"}}
	if err := os.WriteFile(filepath.Join(s.Folder, "0123456789ab-m.gguf"), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	q := understand.Question{Text: "which?", Answers: understand.Facts{{Name: "a", Is: "one"}, {Name: "b", Is: "two"}}}
	if _, err := s.Ask(t.Context(), nil, q); !errors.Is(err, errNotThere) {
		t.Errorf("before it runs: %v", err)
	}
	ctx, end := context.WithCancel(t.Context())
	defer end()
	over := make(chan error, 1)
	go func() {
		over <- s.Run(ctx, func(int64, error) { t.Error("told of what is there already") })
	}()
	for began := time.Now(); s.is.Load() == nil && time.Since(began) < 20*time.Second; {
		time.Sleep(5 * time.Millisecond)
	}
	if got, err := s.Ask(t.Context(), nil, q); err != nil || got["a"] != 0.9 {
		t.Fatalf("it answers %v, %v", got, err)
	}
	socket := s.is.Load().Engine.socket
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
}

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/shell"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// A build with no engine in it goes by the rules alone, and gets nothing it cannot run.
func TestTheSmallModelNeedsItsEngine(t *testing.T) {
	t.Parallel()
	place := t.TempDir()
	self := filepath.Join(place, "openarity")
	if o := helped(shell.Options{Folder: place}, self); o.Small != nil || o.Judge != nil || o.Mind != (understand.Window{}) {
		t.Errorf("with no engine: %+v", o)
	}
	if err := os.Mkdir(filepath.Join(place, "engine"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(place, "engine", "llama-server"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if o := helped(shell.Options{}, self); o.Small != nil {
		t.Error("it comes though there is no folder for it")
	}
	taken := filepath.Join(place, "taken") // where its folder would be made
	if err := os.WriteFile(taken, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	o := helped(shell.Options{Folder: taken}, self)
	if o.Small == nil || o.Judge == nil {
		t.Fatalf("with an engine: %+v", o)
	}
	if _, err := o.Judge.Risky(t.Context(), act.App{Name: "Mail"}, "Publish"); err == nil {
		t.Error("a model that is not there yet knows what a button does")
	}
	if o.Mind.About(t.Context(), "what does she want from me", func(context.Context) (act.Sight, error) {
		t.Error("a window is read for a model that is not there yet")
		return act.Sight{}, nil
	}) {
		t.Error("a model that is not there yet knows what they mean")
	}
	if err := o.Small(t.Context(), func(int64, int64, error) { t.Error("some of it came") }); err == nil || errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "taken") {
		t.Errorf("a folder that cannot be made is told as %v", err)
	}
}

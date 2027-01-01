package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/local"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
	"github.com/LaplacianAI/openarity/apps/device/internal/shell"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

// It hears them where there is a microphone, and an engine for the ear.
func TestAnEarNeedsItsEngine(t *testing.T) {
	t.Parallel()
	place := t.TempDir()
	self := filepath.Join(place, "openarity")
	if err := os.Mkdir(filepath.Join(place, "engine"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(place, "engine", "whisper-server"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if o := helped(shell.Options{Folder: place}, nil, self); len(o.Models) != 0 || o.Ear != nil {
		t.Errorf("with no microphone: %+v", o)
	}
	o := helped(shell.Options{Folder: place, Microphone: deafMic{}}, nil, self)
	if len(o.Models) != 1 || o.Models[0].Job != providers.Hears || o.Models[0].Size != local.WhisperSmall.Size || o.Ear == nil {
		t.Fatalf("with both: %+v", o)
	}
	if got, _, err := o.Ear.Words(t.Context(), nil, speech.How{}); err == nil {
		t.Errorf("an ear that is not there yet hears %q", got)
	}
	if o := helped(shell.Options{Folder: t.TempDir(), Microphone: deafMic{}}, nil, self+"-elsewhere/openarity"); len(o.Models) != 0 || o.Ear == nil || o.Who == nil {
		t.Errorf("with no engine they may choose somebody else: %+v", o)
	}
}

type deafMic struct{}

func (deafMic) Listen(context.Context) (<-chan []byte, error) { return nil, speech.ErrDeaf }
func (deafMic) LeaveOut()                                     {}
func (deafMic) Alone() bool                                   { return false }
func (deafMic) Allow(context.Context) error                   { return nil }

// A build with no engine in it goes by the rules alone, and gets nothing it cannot run.
func TestTheSmallModelNeedsItsEngine(t *testing.T) {
	t.Parallel()
	place := t.TempDir()
	self := filepath.Join(place, "openarity")
	o := helped(shell.Options{Folder: place}, nil, self)
	if len(o.Models) != 0 || o.Who == nil {
		t.Errorf("with no engine: %+v", o)
	}
	if _, err := o.Judge.Risky(t.Context(), act.App{Name: "Mail"}, "Publish"); err == nil {
		t.Error("nobody knows what a button does")
	}
	if err := os.Mkdir(filepath.Join(place, "engine"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(place, "engine", "llama-server"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if o := helped(shell.Options{}, nil, self); len(o.Models) != 0 {
		t.Error("it comes though there is no folder for it")
	}
	taken := filepath.Join(place, "taken") // where its folder would be made
	if err := os.WriteFile(taken, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	o = helped(shell.Options{Folder: taken}, nil, self)
	if len(o.Models) != 1 || o.Models[0].Job != providers.Decides || o.Models[0].Size != local.Qev.Size {
		t.Fatalf("with an engine: %+v", o)
	}
	if s, is := o.Shelf.(*local.Shelf); !is || s.By(providers.Decides, local.Qev) == nil || s.By(providers.Hears, local.Qwen) == nil || s.By(providers.Hears, local.WhisperSmall) != nil || s.By(providers.Says, local.Qev) != nil {
		t.Error("a model may be got that no engine here runs")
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
	if o.Ear != nil {
		t.Error("it has an ear, and nothing that runs it")
	}
	if not := o.Who.Choose(providers.Chosen{Decides: providers.Choice{By: providers.Rules}}); len(not) != 0 {
		t.Fatal(not)
	}
	rests, over := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer over()
	if err := o.Models[0].Run(rests, func(int64, int64, error) {}); err != nil {
		t.Errorf("while the rules decide it comes all the same: %v", err)
	}
	if not := o.Who.Choose(providers.Chosen{}); len(not) != 0 {
		t.Fatal(not)
	}
	if err := o.Models[0].Run(t.Context(), func(at, of int64, _ error) {
		if at < of {
			t.Error("some of it came")
		}
	}); err == nil || errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "taken") {
		t.Errorf("a folder that cannot be made is told as %v", err)
	}

	// Another one that they got runs in its place, and of a job that has no engine none is told.
	if len(o.Others) != 1 || o.Others[0].Job != providers.Decides || o.Shelf == nil {
		t.Fatalf("they may get %+v", o.Others)
	}
	if _, over := o.Shelf.Runs(t.Context(), providers.Hears, local.WhisperSmall); <-over == nil {
		t.Error("an ear is tried with nothing that runs it")
	}
	kev := local.Kev
	if not := o.Who.Choose(providers.Chosen{Decides: providers.Choice{By: providers.Here, Model: kev.ID()}}.Gets(providers.Decides, kev, true)); len(not) != 0 {
		t.Fatal(not)
	}
	var size int64
	if err := o.Models[0].Run(t.Context(), func(_, of int64, _ error) { size = of }); err == nil || size != kev.Size {
		t.Errorf("one of %d bytes comes, want %d (%v)", size, kev.Size, err)
	}
}

// The better ear takes more memory. Where there is little of it, or no engine for the one, it is the other.
func TestWhichEarComesFirst(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		memory             int64
		byLlama, byWhisper bool
		usual, other       string
	}{
		{16 << 30, true, true, "Qwen3-ASR 0.6B", "Whisper small"},
		{8 << 30, true, true, "Whisper small", "Qwen3-ASR 0.6B"},
		{16 << 30, false, true, "Whisper small", ""},
		{8 << 30, true, false, "Qwen3-ASR 0.6B", ""},
	} {
		usual, others := hears(c.memory, c.byLlama, c.byWhisper)
		other := ""
		if len(others) > 0 {
			other = others[0].name
		}
		if usual.name != c.usual || other != c.other {
			t.Errorf("%+v: %q comes first, and %q may be got", c, usual.name, other)
		}
	}
}

// A voice comes only once they got it, as macOS has its own.
func TestAVoiceNeedsItsEngine(t *testing.T) {
	t.Parallel()
	place := t.TempDir()
	self := filepath.Join(place, "openarity")
	mute := struct{ speech.Speaker }{}
	if err := os.Mkdir(filepath.Join(place, "engine"), 0o700); err != nil {
		t.Fatal(err)
	}
	if o := helped(shell.Options{Folder: place, Speaker: mute}, aVoice{}, self); len(o.Models) != 0 || len(o.Others) != 0 || o.Who.VoiceFor("en-IN") != "Rishi" {
		t.Errorf("with no engine: %+v", o)
	}
	if err := os.WriteFile(filepath.Join(place, "engine", "audiocpp-server"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	o := helped(shell.Options{Folder: place, Speaker: mute}, aVoice{}, self)
	if len(o.Models) != 1 || o.Models[0].Job != providers.Says || o.Models[0].Name != "" || len(o.Others) != 1 || o.Others[0].File.ID() != local.Pocket.ID() || o.Who.VoiceFor("en-IN") != "Rishi" {
		t.Fatalf("with one: %+v", o)
	}
	if s, is := o.Shelf.(*local.Shelf); !is || s.By(providers.Says, local.Pocket) == nil || s.By(providers.Hears, local.WhisperSmall) != nil {
		t.Error("the wrong ones may be got")
	} else if by := s.By(providers.Says, local.Pocket).By; !slices.Equal(by, []string{"--backend", "metal"}) {
		t.Errorf("it computes with %q", by)
	}
	rests, over := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer over()
	if err := o.Models[0].Run(rests, func(at, of int64, _ error) {
		if at < of {
			t.Error("something comes for the voices of the system")
		}
	}); err != nil {
		t.Error(err)
	}
	if entries, _ := os.ReadDir(filepath.Join(place, "models")); len(entries) != 0 {
		t.Errorf("it got %v", entries)
	}
}

type aVoice struct{ speech.Voice }

func (aVoice) For(string) string { return "Rishi" }

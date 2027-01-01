package main

import (
	"encoding/json"
	"io"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/shell"
)

// The window that started it talks to it over a pipe, and it ends with that.
//
//nolint:paralleltest // the key store is the process's
func TestItRunsBeneathItsWindow(t *testing.T) {
	keyring.MockInit()
	t.Setenv("HOME", t.TempDir())
	in, does := io.Pipe()
	shows, out := io.Pipe()
	over := make(chan error, 1)
	own := pretend.New(&pretend.Program{App: act.App{PID: os.Getppid(), Name: "Openarity"}})
	go func() { over <- runs(t.Context(), atMac{dana{t}, own}, in, out, false) }()
	var now shell.Shows
	if err := json.NewDecoder(shows).Decode(&now); err != nil || now.Linked != nil || !now.Allowed || !now.May {
		t.Errorf("it begins with %+v (%v)", now, err)
	}
	_ = does.Close()
	if err := <-over; err != nil {
		t.Errorf("it ends with %v", err)
	}
}

func TestItSaysSoWhereItHasNoHands(t *testing.T) {
	t.Parallel()
	if err := runs(t.Context(), atMac{dana{t}, nil}, nil, io.Discard, false); err == nil {
		t.Error("it runs with no hands")
	}
}

// The app goes on without whatever it is not given, and tells nobody. So all it may have is here, but
// for what this Mac of a test has not.
func TestTheAppHasAllOfThisMac(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	hands := pretend.New(&pretend.Program{App: act.App{PID: os.Getppid(), Name: "Openarity"}})
	o := helped(of(atMac{dana{t}, hands}, hands), nil, "/nowhere/openarity")
	without := []string{
		"Show",                       // comes as it runs (shell.Serve)
		"Quiet",                      // it was not quit
		"Microphone", "Ear", "Tells", // no microphone
		"Voice", "Speaker", "Voices", // nor a voice
		"Models", "Others", "Shelf", // no engine lies beside this program
	}
	if me() == "" {
		without = append(without, "Me")
	}
	is := reflect.ValueOf(o)
	for i := range is.NumField() {
		if name := is.Type().Field(i).Name; is.Field(i).IsZero() != slices.Contains(without, name) {
			t.Errorf("it has no %s: %v", name, is.Field(i).IsZero())
		}
	}
}

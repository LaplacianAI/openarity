package main

import (
	"encoding/json"
	"io"
	"os"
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
	go func() { over <- runs(t.Context(), atMac{dana{t}, own}, in, out) }()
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
	if err := runs(t.Context(), atMac{dana{t}, nil}, nil, io.Discard); err == nil {
		t.Error("it runs with no hands")
	}
}

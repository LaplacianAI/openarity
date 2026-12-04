package sandboxd_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox"
	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox/sandboxd"
)

func TestExitedSaysHowTheRoomsCommandEnded(t *testing.T) {
	t.Parallel()
	s := newServer(t, http.StatusOK, `{"state":"exited","exit_code":137,"out_of_memory":true,"output":"Killed"}`)
	c := sandboxd.New(s.URL, "tok", s.Client())
	e, err := c.Exited(t.Context(), "r1")
	if err != nil || e == nil || *e != (sandbox.Exit{Code: 137, OutOfMemory: true, Output: "Killed"}) {
		t.Fatalf("Exited = %+v, %v", e, err)
	}
	if got := s.last(t); got.Method != "GET" || got.Path != "/v1/rooms/r1" || got.Auth != "Bearer tok" {
		t.Fatalf("request = %+v", got)
	}
}

func TestExitedIsNilWhileTheCommandRunsOrBeforeItStarts(t *testing.T) {
	t.Parallel()
	for _, reply := range []string{`{"state":"running"}`, `{"state":"not started"}`} {
		s := newServer(t, http.StatusOK, reply)
		c := sandboxd.New(s.URL, "tok", s.Client())
		if e, err := c.Exited(t.Context(), "r1"); e != nil || err != nil {
			t.Errorf("%s: Exited = %+v, %v; want nil, nil", reply, e, err)
		}
	}
}

// A sandboxd older than the route answers 405, as Go's mux does for a method
// a path lacks: it cannot tell, which is not an error.
func TestAnOlderSandboxdCannotTell(t *testing.T) {
	t.Parallel()
	s := newServer(t, http.StatusMethodNotAllowed, "Method Not Allowed\n")
	c := sandboxd.New(s.URL, "tok", s.Client())
	if e, err := c.Exited(t.Context(), "r1"); e != nil || err != nil {
		t.Fatalf("Exited = %+v, %v; want nil, nil", e, err)
	}
}

func TestExitedOfAnUnknownRoomIsErrNotFound(t *testing.T) {
	t.Parallel()
	s := newServer(t, http.StatusNotFound, `{"error":"no such room"}`)
	c := sandboxd.New(s.URL, "tok", s.Client())
	if _, err := c.Exited(t.Context(), "gone"); !errors.Is(err, sandbox.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

// Only Exited reads a 405 as an older sandboxd; another call says what it
// was answered.
func TestA405ElsewhereIsAnError(t *testing.T) {
	t.Parallel()
	s := newServer(t, http.StatusMethodNotAllowed, "Method Not Allowed\n")
	c := sandboxd.New(s.URL, "tok", s.Client())
	if err := c.Start(t.Context(), "r1", []string{"x"}); err == nil || !strings.Contains(err.Error(), "answered 405") {
		t.Fatalf("Start = %v, want an error saying 405", err)
	}
}

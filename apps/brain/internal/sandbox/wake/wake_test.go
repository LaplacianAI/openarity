package wake_test

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox/wake"
)

func key(k string) func() (string, error) { return func() (string, error) { return k, nil } }

func TestWakeSendsTheKeyAsABearerToken(t *testing.T) {
	t.Parallel()

	var method, auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, auth = r.Method, r.Header.Get("Authorization")
	}))
	t.Cleanup(srv.Close)

	var logs bytes.Buffer
	w := wake.New(srv.Client(), slog.New(slog.NewTextHandler(&logs, nil)))
	w.Wake(uuid.New(), srv.URL, key("ibk_secret"))
	w.Wait()

	if method != http.MethodPost || auth != "Bearer ibk_secret" {
		t.Errorf("sent %s with Authorization %q", method, auth)
	}
	if strings.Contains(logs.String(), "ibk_secret") {
		t.Errorf("the key reached the log: %s", logs.String())
	}
}

// A busy team has many calls failing at once; the host's wake waits for the
// machine, so one request a window is all it is sent.
func TestWakeAsksOncePerTeamInAWindow(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	t.Cleanup(srv.Close)

	w := wake.New(srv.Client(), slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	a, b := uuid.New(), uuid.New()
	for range 5 {
		w.Wake(a, srv.URL, key("k"))
	}
	w.Wake(b, srv.URL, key("k"))
	w.Wait()

	if got := calls.Load(); got != 2 {
		t.Errorf("%d requests for two teams, want 2", got)
	}
}

// A host that refuses, such as a cooldown, is logged with its code, and the
// caller never hears of it.
func TestWakeLogsTheCodeTheHostRefusedWith(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":{"code":"machine_cooldown","message":"ibk_secret"}}`))
	}))
	t.Cleanup(srv.Close)

	var logs bytes.Buffer
	w := wake.New(srv.Client(), slog.New(slog.NewTextHandler(&logs, nil)))
	w.Wake(uuid.New(), srv.URL, key("ibk_secret"))
	w.Wait()

	if !strings.Contains(logs.String(), "machine_cooldown") || !strings.Contains(logs.String(), "409") {
		t.Errorf("logged %q", logs.String())
	}
	if strings.Contains(logs.String(), "ibk_secret") {
		t.Errorf("the host's message reached the log: %s", logs.String())
	}
}

func TestWakeSendsNothingWhenTheKeyCannotBeRead(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	t.Cleanup(srv.Close)

	var logs bytes.Buffer
	w := wake.New(srv.Client(), slog.New(slog.NewTextHandler(&logs, nil)))
	w.Wake(uuid.New(), srv.URL, func() (string, error) { return "", errors.New("no such secret") })
	w.Wait()

	if calls.Load() != 0 || !strings.Contains(logs.String(), "could not be read") {
		t.Errorf("%d requests, logged %q", calls.Load(), logs.String())
	}
}

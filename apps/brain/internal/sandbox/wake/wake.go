// Package wake wakes a sandbox machine that its host paused for being idle.
//
// A paused machine answers nothing, and traffic to it does not wake it, so a
// room made there times out until something calls the host's own wake URL. The
// brain does, when a call to the machine did not answer: in the background,
// so the call fails as it did, and the run that waits on it tries again a
// minute later, when the machine is up.
package wake

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	// Every is the least time between two wakes of a team's machine. A busy
	// team has many calls failing at once, and the host's wake waits for the
	// machine, so one is enough.
	Every = 30 * time.Second
	// Timeout bounds one wake. Instabox's waits up to 45 seconds for the
	// machine to resume.
	Timeout = time.Minute

	maxReply = 4 << 10
)

// Waker sends the wake request. Its client decides what the URL may reach:
// the host is a public service, so a client that dials public addresses only.
type Waker struct {
	client *http.Client
	logger *slog.Logger
	now    func() time.Time

	mu   sync.Mutex
	last map[uuid.UUID]time.Time
	wg   sync.WaitGroup
}

func New(client *http.Client, logger *slog.Logger) *Waker {
	return &Waker{client: client, logger: logger, now: time.Now, last: map[uuid.UUID]time.Time{}}
}

// Wake asks url to wake the team's machine, with the key it reads, unless
// the team's was asked less than Every ago. It returns at once: the request is
// made in the background, and nothing of it reaches the caller. The key is
// read only when a request is made.
func (w *Waker) Wake(team uuid.UUID, url string, key func() (string, error)) {
	w.mu.Lock()
	now := w.now()
	if at, ok := w.last[team]; ok && now.Sub(at) < Every {
		w.mu.Unlock()
		return
	}
	w.last[team] = now
	w.mu.Unlock()

	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		w.send(team, url, key)
	}()
}

// Wait returns when every wake started so far has ended.
func (w *Waker) Wait() { w.wg.Wait() }

func (w *Waker) send(team uuid.UUID, url string, key func() (string, error)) {
	token, err := key()
	if err != nil {
		w.logger.Warn("sandbox wake: the key could not be read", "team", team, "error", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, nil)
	if err != nil {
		w.logger.Warn("sandbox wake: the URL is not usable", "team", team, "error", err)
		return
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := w.client.Do(req)
	if err != nil {
		// The URL carries no credentials and the key is a header, so the
		// error holds neither.
		w.logger.Warn("sandbox wake: the request failed", "team", team, "error", err)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 == 2 {
		w.logger.Info("sandbox wake: the machine is awake", "team", team)
		return
	}
	// The host says why in an error code, such as machine_cooldown, which
	// ends by itself.
	var e struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxReply))
	_ = json.Unmarshal(raw, &e)
	w.logger.Warn("sandbox wake: the host did not wake the machine", "team", team, "status", resp.StatusCode, "code", e.Error.Code)
}

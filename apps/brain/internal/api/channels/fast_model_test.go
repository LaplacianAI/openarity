package channels

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// asked is a model gateway: what it says to each name, and which it was asked for.
type asked struct {
	names []string
	err   error
	slow  time.Duration
}

func (a *asked) Answers(ctx context.Context, model string) error {
	a.names = append(a.names, model)
	select {
	case <-time.After(a.slow):
		return a.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// The team's app takes a fast model once that has answered. One that does not leaves the
// channel as it was, and the person is told why.
func TestAFastModelIsAskedBeforeItIsSaved(t *testing.T) {
	t.Parallel()
	const old = "the-old-one"
	for name, c := range map[string]struct {
		provider, body string
		has            string
		says           error
		slow           time.Duration
		code           int
		told           string // in the answer
		asked          bool
		then           string // what the channel has after it
	}{
		"one that answers":     {"device", `{"fast_model":" quick-one "}`, "", nil, 0, 200, `"fast_model":"quick-one"`, true, "quick-one"},
		"another":              {"device", `{"fast_model":"quick-one"}`, old, nil, 0, 200, `"fast_model":"quick-one"`, true, "quick-one"},
		"the same again":       {"device", `{"fast_model":"the-old-one"}`, old, errors.New("down"), 0, 200, `"fast_model":"the-old-one"`, false, old},
		"none by null":         {"device", `{"fast_model":null}`, old, nil, 0, 200, `"fast_model":null`, false, ""},
		"none by nothing":      {"device", `{"fast_model":" "}`, old, nil, 0, 200, `"fast_model":null`, false, ""},
		"left alone":           {"device", `{"name":"Our app"}`, old, nil, 0, 200, `"fast_model":"the-old-one"`, false, old},
		"a name nobody has":    {"device", `{"fast_model":"quik"}`, old, ModelRefused("it answered 404 Not Found"), 0, 400, `"quik" was not saved: it answered 404 Not Found`, true, old},
		"no gateway":           {"device", `{"fast_model":"quick-one"}`, old, errors.New("dial tcp 10.0.0.7: refused"), 0, 502, `the model gateway did not answer. Try again`, true, old},
		"one that is slow":     {"device", `{"fast_model":"quick-one"}`, old, nil, time.Minute, 502, `did not answer within 10s`, true, old},
		"too long":             {"device", `{"fast_model":"` + strings.Repeat("x", 201) + `"}`, old, nil, 0, 400, "fast_model: ", false, old},
		"more than a line":     {"device", `{"fast_model":"a\nb"}`, old, nil, 0, 400, "fast_model: ", false, old},
		"where none can be":    {"slack", `{"fast_model":"quick-one"}`, "", nil, 0, 400, "the slack provider has no computers to work", false, ""},
		"none where none is":   {"slack", `{"fast_model":null}`, "", nil, 0, 400, "the slack provider has no computers to work", false, ""},
		"beside what is wrong": {"device", `{"fast_model":"quick-one","reply_mode":"x"}`, old, nil, 0, 400, `"final" or "events"`, false, old},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				ch := channelOf(c.provider)
				if c.has != "" {
					ch.FastModel = &c.has
				}
				s, gateway := &fakeStore{channels: []db.Channel{ch}}, &asked{err: c.says, slow: c.slow}
				rec := serveBots(t.Context(), t, func(h *handler) { h.models = gateway }, &telegramAPI{}, s, &fakeSecrets{}, admin(ch), http.MethodPatch, channelPath(ch.TeamID, ch.ID), c.body)
				if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.told) || strings.Contains(rec.Body.String(), "10.0.0.7") {
					t.Errorf("%d %s, want %d and %q", rec.Code, rec.Body, c.code, c.told)
				}
				if got := len(gateway.names) > 0; got != c.asked {
					t.Errorf("asked %q, want %v", gateway.names, c.asked)
				}
				got := ""
				if f := s.channels[0].FastModel; f != nil {
					got = *f
				}
				if got != c.then || c.code != 200 && len(s.updates) != 0 {
					t.Errorf("the channel has %q after %d changes, want %q", got, len(s.updates), c.then)
				}
			})
		})
	}
}

// A brain that knows no gateway keeps the name as it is given, as an agent's model is. Who
// reads a channel is told whether it may have one.
func TestAFastModelWithNobodyToAsk(t *testing.T) {
	t.Parallel()
	for provider, takes := range map[string]bool{"device": true, "slack": false, "dashboard": false} {
		ch := channelOf(provider)
		s := &fakeStore{channels: []db.Channel{ch}}
		body := `{"notify_strangers":false}`
		if takes {
			body = `{"fast_model":"quick-one"}`
		} else if provider == "dashboard" {
			continue // nothing of it can be changed
		}
		rec := serveBots(t.Context(), t, nil, &telegramAPI{}, s, &fakeSecrets{}, admin(ch), http.MethodPatch, channelPath(ch.TeamID, ch.ID), body)
		var got map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", provider, rec.Code, rec.Body)
		}
		if got["takes_fast_model"] != takes || (got["fast_model"] == "quick-one") != takes {
			t.Errorf("%s: %v", provider, got)
		}
	}
}

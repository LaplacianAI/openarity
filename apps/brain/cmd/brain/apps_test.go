package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/appsproxy"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/sessions"
	"github.com/LaplacianAI/openarity/apps/brain/internal/config"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/runtime"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// Each refusal of the runtime's is named in the sessions API's words, which
// is all its handler knows to answer by; a refusal's reason is the runtime's.
func TestAnAppCallsRefusalsAreNamedForTheAPI(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
		want func(error) bool
	}{
		{"gone", runtime.ErrAppGone, func(e error) bool { return errors.Is(e, sessions.ErrAppGone) }},
		{"not yet agreed", runtime.ErrConsentRequired, func(e error) bool { return errors.Is(e, sessions.ErrConsentRequired) }},
		{"not answered", runtime.ErrAppCallFailed, func(e error) bool { return errors.Is(e, sessions.ErrAppUnanswered) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := named(c.err); !c.want(got) {
				t.Errorf("%v became %v", c.err, got)
			}
		})
	}
	for _, refusal := range []error{runtime.ErrAppsOff, runtime.ErrNotForApps, runtime.ErrAppDenied, runtime.ErrAppNeedsOther} {
		t.Run(refusal.Error(), func(t *testing.T) {
			var r *sessions.AppRefused
			if got := named(refusal); !errors.As(got, &r) || r.Reason != refusal.Error() {
				t.Errorf("became %v, want a refusal saying it", got)
			}
		})
	}
	for _, busy := range []*runtime.AppBusyError{
		{Wait: 1500 * time.Millisecond},
		{Wait: time.Second, InProgress: true},
	} {
		t.Run(busy.Error(), func(t *testing.T) {
			var got *sessions.AppBusy
			if err := named(fmt.Errorf("pace: %w", busy)); !errors.As(err, &got) || got.Wait != busy.Wait || got.Error() != busy.Error() {
				t.Errorf("became %v, want its wait and its words", err)
			}
		})
	}
	t.Run("no word for it", func(t *testing.T) {
		other := errors.New("the database went away")
		if got := named(other); !errors.Is(got, other) || got.Error() != other.Error() {
			t.Errorf("became %v", got)
		}
	})
}

// A yes is named the same on both sides: the request's words are the
// runtime's Consent as they are.
func TestAnAppCallsConsentIsNamedAlikeOnBothSides(t *testing.T) {
	for api, rt := range map[string]runtime.Consent{
		sessions.ConsentOnce:         runtime.ConsentOnce,
		sessions.ConsentConversation: runtime.ConsentConversation,
	} {
		if api != string(rt) {
			t.Errorf("the API's %q is the runtime's %q", api, rt)
		}
	}
}

// The runtime measures an app event with the longest ref the API names one
// by: a longer ref could take an event it fitted past one stream line.
func TestTheLongestAppRefIsTheOneTheRuntimeMeasures(t *testing.T) {
	if got := len(sessions.AppRef(uuid.Max, math.MaxInt32)); got != runtime.MaxAppRefBytes {
		t.Errorf("the longest ref is %d bytes, the runtime measures %d", got, runtime.MaxAppRefBytes)
	}
}

// The API holds an app's call open as long as the runtime may take on it:
// shorter, and a slow call's answer is cut after it was made.
func TestTheAPIHoldsAnAppsCallAsLongAsTheRuntimeMayTake(t *testing.T) {
	var calls sessions.AppCalls = appCalls{caller: runtime.NewAppCaller(nil, nil, quietLogger())}
	if got := calls.Window(); got != runtime.AppCallWindow {
		t.Errorf("the API holds a call %v, the runtime may take %v", got, runtime.AppCallWindow)
	}
}

// A made call's record is given up before the API's budget to write its
// answer is spent: longer, and a slow database cuts the answer.
func TestAnAppCallsRecordEndsInsideTheAPIsWriteBudget(t *testing.T) {
	if runtime.AppRecordTime >= api.WriteBudget {
		t.Errorf("a record may take %v, the API's answer %v", runtime.AppRecordTime, api.WriteBudget)
	}
}

// The API reads an app event as the runtime writes it: the page, and the
// server whose team and apps decide who sees it.
func TestAnAppEventIsReadAsTheRuntimeWritesIt(t *testing.T) {
	written := runtime.AppEvent{App: stream.App{Page: "abc", Tool: "chart"}, ServerID: uuid.New()}
	raw, err := json.Marshal(written)
	if err != nil {
		t.Fatal(err)
	}
	var read sessions.AppEvent
	if err := json.Unmarshal(raw, &read); err != nil {
		t.Fatal(err)
	}
	if read.ServerID != written.ServerID || read.Page != written.Page || read.Tool != written.Tool {
		t.Errorf("read %+v from %s, want %+v", read, raw, written)
	}
}

// The apps host is served when APPS_ORIGIN is set, and only then.
func TestTheAppsHostIsMountedWhenAppsAreOn(t *testing.T) {
	mounted := func(cfg *config.Config) bool {
		for _, r := range routersFor(t, cfg) {
			if _, ok := r.(*appsproxy.Router); ok {
				return true
			}
		}
		return false
	}
	on := &config.Config{Environment: config.EnvironmentProduction, AppsOrigin: "https://apps.example.com", PublicURL: "https://openarity.example.com"}
	if !mounted(on) {
		t.Error("APPS_ORIGIN is set and the apps host is not served")
	}
	if mounted(&config.Config{Environment: config.EnvironmentProduction, PublicURL: "https://openarity.example.com"}) {
		t.Error("APPS_ORIGIN is empty and the apps host is served")
	}
}

// An apps origin the router cannot use stops the brain, rather than one
// serving without its apps host.
func TestAnAppsOriginTheRouterCannotUseIsAnError(t *testing.T) {
	cfg := &config.Config{Environment: config.EnvironmentProduction, AppsOrigin: "https://apps.example.com", PublicURL: "openarity"}
	if _, err := newRouters(cfg, discardLogger(), nil, nil, nil, nil, gateway.Registry{}, nil, nil, nil, nil, nil, nil, nil, nil); err == nil {
		t.Error("newRouters took a dashboard origin with no host")
	}
}

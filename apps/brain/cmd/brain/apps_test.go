package main

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api/sessions"
	"github.com/LaplacianAI/openarity/apps/brain/internal/runtime"
)

// Each refusal of the runtime's is named in the sessions API's words, which
// is all its handler knows to answer by; a refusal's reason is the runtime's.
func TestAnAppCallsRefusalsAreNamedForTheAPI(t *testing.T) {
	for _, c := range []struct {
		err  error
		want func(error) bool
	}{
		{runtime.ErrAppGone, func(e error) bool { return errors.Is(e, sessions.ErrAppGone) }},
		{runtime.ErrConsentRequired, func(e error) bool { return errors.Is(e, sessions.ErrConsentRequired) }},
		{runtime.ErrAppCallFailed, func(e error) bool { return errors.Is(e, sessions.ErrAppUnanswered) }},
	} {
		if got := named(c.err); !c.want(got) {
			t.Errorf("%v became %v", c.err, got)
		}
	}
	for _, refusal := range []error{runtime.ErrAppsOff, runtime.ErrNotForApps, runtime.ErrAppDenied, runtime.ErrAppNeedsOther} {
		var r *sessions.AppRefused
		if got := named(refusal); !errors.As(got, &r) || r.Reason != refusal.Error() {
			t.Errorf("%v became %v, want a refusal saying it", refusal, got)
		}
	}
	var busy *sessions.AppBusy
	if got := named(&runtime.AppBusyError{Wait: 1500 * time.Millisecond}); !errors.As(got, &busy) || busy.Wait != 1500*time.Millisecond {
		t.Errorf("a call past its pace became %v, want how long to wait", got)
	}
	other := errors.New("the database went away")
	if got := named(other); !errors.Is(got, other) || got.Error() != other.Error() {
		t.Errorf("an error the API has no word for became %v", got)
	}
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

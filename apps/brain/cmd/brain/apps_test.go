package main

import (
	"errors"
	"testing"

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
	other := errors.New("the database went away")
	if got := named(other); !errors.Is(got, other) || got.Error() != other.Error() {
		t.Errorf("an error the API has no word for became %v", got)
	}
}

package main

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api/sessions"
	"github.com/LaplacianAI/openarity/apps/brain/internal/runtime"
)

// appCalls is the runtime's AppCaller behind the sessions API: its refusals
// named in the API's own words, which is all the handler knows of the
// runtime. The call is modelled on both sides of it because neither package
// imports the other; apps_test.go pins what they must agree on.
type appCalls struct{ caller *runtime.AppCaller }

func (a appCalls) Call(ctx context.Context, c sessions.AppCall) (json.RawMessage, error) {
	raw, err := a.caller.Call(ctx, runtime.AppCall{
		TeamID: c.TeamID, SessionID: c.SessionID, RunID: c.RunID, Seq: c.Seq, Ref: c.Ref,
		By: c.By, Tool: c.Tool, Arguments: c.Arguments, Consent: runtime.Consent(c.Consent),
	})
	return raw, named(err)
}

// named is err in the sessions API's words, where it has one.
func named(err error) error {
	switch {
	case errors.Is(err, runtime.ErrAppGone):
		return errors.Join(sessions.ErrAppGone, err)
	case errors.Is(err, runtime.ErrConsentRequired):
		return errors.Join(sessions.ErrConsentRequired, err)
	case errors.Is(err, runtime.ErrAppsOff), errors.Is(err, runtime.ErrNotForApps),
		errors.Is(err, runtime.ErrAppDenied), errors.Is(err, runtime.ErrAppNeedsOther):
		return &sessions.AppRefused{Reason: err.Error()}
	case errors.Is(err, runtime.ErrAppBusy):
		var busy *runtime.AppBusyError
		if !errors.As(err, &busy) {
			busy = &runtime.AppBusyError{}
		}
		return &sessions.AppBusy{Wait: busy.Wait}
	case errors.Is(err, runtime.ErrAppCallFailed):
		return errors.Join(sessions.ErrAppUnanswered, err)
	}
	return err
}

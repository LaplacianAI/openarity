package agents

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/harness"
)

// The code mode is off unless given, round-trips on its own, and a PUT
// that says nothing of it takes it away.
func TestCodeModeRoundTrips(t *testing.T) {
	t.Parallel()

	team := uuid.New()
	s := newFakeStore()
	a := &fakeAuthz{allowed: true}
	u := memberOf(team)

	rec := call(t, s, a, u, http.MethodPost, collection(team), body("lead"))
	if rec.Code != http.StatusCreated || decode(t, rec).Code || s.created[0].Code ||
		!strings.Contains(rec.Body.String(), `"code":false`) {
		t.Fatalf("created without it: %d %s, stored %v", rec.Code, rec.Body, s.created[0].Code)
	}

	granted := body("planner")
	granted["code"] = true
	rec = call(t, s, a, u, http.MethodPost, collection(team), granted)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	created := decode(t, rec)
	if !created.Code || !s.created[1].Code || created.Web || created.Browser {
		t.Fatalf("answered %+v, stored %v: want the code mode alone", created, s.created[1].Code)
	}
	if got := decode(t, call(t, s, a, u, http.MethodGet, one(team, created.ID), nil)); !got.Code {
		t.Error("read back without it")
	}
	if rec := call(t, s, a, u, http.MethodGet, collection(team), nil); !strings.Contains(rec.Body.String(), `"code":true`) {
		t.Errorf("the list does not say it: %s", rec.Body)
	}
	rec = call(t, s, a, u, http.MethodPut, one(team, created.ID), body("planner"))
	if rec.Code != http.StatusOK || decode(t, rec).Code || s.updated[0].Code {
		t.Errorf("after a replace without it: %d, answered %v, stored %v", rec.Code, decode(t, rec).Code, s.updated[0].Code)
	}

	b := body("lead")
	b["code"] = "yes"
	if rec := call(t, s, a, u, http.MethodPost, collection(team), b); rec.Code != http.StatusBadRequest {
		t.Errorf("code that is not a boolean: %d %s", rec.Code, rec.Body)
	}
}

// What an agent is, said back as a request, keeps its code mode: a
// blueprint exported and applied again grants what it granted.
func TestTheRequestOfAnAgentKeepsItsCodeMode(t *testing.T) {
	t.Parallel()

	a := anAgent(uuid.New(), "planner")
	a.Code = true
	req, err := harness.RequestOf(a)
	if err != nil || req.Code == nil || !*req.Code {
		t.Fatalf("RequestOf code = %v, %v", req.Code, err)
	}
	cols, err := harness.Columns(req)
	if err != nil || !cols.Code || !harness.UpdateParams(a.ID, cols).Code {
		t.Errorf("Columns code = %v, %v; want it kept through an update", cols.Code, err)
	}
}

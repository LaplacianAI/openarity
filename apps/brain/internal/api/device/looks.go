package device

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

const (
	// maxScreen is the most a window may say, in bytes: some hundred lines of a
	// list. The app shows what fits, and says that there is more.
	maxScreen = 64 << 10
	// maxDone and maxLine are the most steps an answer may tell of, and the
	// most each line of it may be, in bytes.
	maxDone, maxLine = 200, 2 << 10
	// maxAnswer is the most an answer takes in a request, where a byte of it may
	// be escaped as six, and what stands around it.
	maxAnswer = 6*(maxScreen+(maxDone+1)*maxLine) + 16<<10
)

var (
	screenRule = fmt.Sprintf("screen must be at most %d KiB, with no NUL character", maxScreen>>10)
	doneRule   = fmt.Sprintf("done must be at most %d lines, and each of them and problem at most %d KiB, with no NUL character", maxDone, maxLine>>10)
)

func badScreen(s *string) bool {
	return s != nil && (len(*s) > maxScreen || strings.ContainsRune(*s, 0))
}

// lookProblem is what is wrong with an answer to a look, or nothing.
func lookProblem(a lookAnswer) string {
	bad := func(line string) bool { return len(line) > maxLine || strings.ContainsRune(line, 0) }
	switch {
	case a.Still != "" && a.Still != db.LookWorking && a.Still != db.LookAsking:
		return "still must be working or asking, or left out with the answer"
	case a.Still != "" && (len(a.Done) > 0 || a.Problem != "" || a.Screen != nil):
		return "still comes alone: the answer is sent once there is one"
	case badScreen(a.Screen):
		return screenRule
	case len(a.Done) > maxDone || slices.ContainsFunc(a.Done, bad) || bad(a.Problem):
		return doneRule
	}
	return ""
}

// look takes what this computer says to an agent's look: that its steps go on,
// that its person is asked something here first, or what was done and the window
// as it is now. Only a run at work on this computer has a look for it to
// answer, and each is answered once: the same answer sent again after a lost
// connection is taken for given.
func (h *handler) look(w http.ResponseWriter, r *http.Request, s speaker) {
	var req lookAnswer
	if !api.DecodeJSONWithin(w, r, &req, maxAnswer) {
		return
	}
	if problem := lookProblem(req); problem != "" {
		http.Error(w, problem, http.StatusBadRequest)
		return
	}
	state, look := req.Still, r.PathValue("look")
	if state == "" {
		state = db.LookAnswered
	}
	_, err := h.store.AnswerLook(r.Context(), db.AnswerLookParams{
		RunID: req.RunID, DeviceID: s.Device.ID, Look: look, State: state,
		Done: append([]string{}, req.Done...), Problem: req.Problem, Screen: req.Screen,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		var answered bool
		if answered, err = h.store.LookAnswered(r.Context(), db.LookAnsweredParams{RunID: req.RunID, Look: look, DeviceID: s.Device.ID}); err == nil && !answered {
			http.Error(w, "no run at work on this computer waits for that look", http.StatusNotFound)
			return
		}
	}
	if err != nil {
		h.fail(w, r, "failed to keep what a computer answered to a look", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

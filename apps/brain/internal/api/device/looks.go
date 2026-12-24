package device

import (
	"errors"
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
	maxDone, maxLine = 200, 4 << 10

	screenRule = "screen must be at most 64 KiB, with no NUL character"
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
		return "done must be at most 200 lines, and each of them and problem at most 4 KiB, with no NUL character"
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
	if !api.DecodeJSON(w, r, &req) {
		return
	}
	if problem := lookProblem(req); problem != "" {
		http.Error(w, problem, http.StatusBadRequest)
		return
	}
	state, call := req.Still, r.PathValue("callID")
	if state == "" {
		state = db.LookAnswered
	}
	_, err := h.store.AnswerLook(r.Context(), db.AnswerLookParams{
		RunID: req.RunID, DeviceID: s.Device.ID, CallID: call, State: state,
		Done: append([]string{}, req.Done...), Problem: req.Problem, Screen: req.Screen,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		var answered bool
		if answered, err = h.store.LookAnswered(r.Context(), db.LookAnsweredParams{RunID: req.RunID, CallID: call, DeviceID: s.Device.ID}); err == nil && !answered {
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

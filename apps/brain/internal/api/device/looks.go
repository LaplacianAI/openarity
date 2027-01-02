package device

import (
	"bytes"
	"errors"
	"fmt"
	"image/jpeg"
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
	// maxPicture is the most a picture of a window may be, in bytes, and maxSide
	// how many dots wide and high. maxPatches is how many squares of patchSide
	// dots cover it at most: a provider makes a larger one smaller, unsaid, and
	// what a model points at in that is somewhere else in the window.
	maxPicture, maxSide   = 512 << 10, 1280
	maxPatches, patchSide = 1568, 28
	// maxMoments is the most that all pictures of times before a look may be
	// together, in bytes.
	maxMoments = 1 << 20
	// maxAnswer is the most an answer takes in a request, where a byte of it may
	// be escaped as six, three of a picture take four, and what stands around it.
	maxAnswer = 6*(maxScreen+(maxDone+1)*maxLine) + (maxPicture+maxMoments)/3*4 + 16<<10
)

var (
	pictureRule = fmt.Sprintf("picture must be a JPEG of at most %d KiB, %d dots on each side and %d squares of %d dots, that comes with screen", maxPicture>>10, maxSide, maxPatches, patchSide)
	screenRule  = fmt.Sprintf("screen must be at most %d KiB, with no NUL character", maxScreen>>10)
	momentsRule = fmt.Sprintf("moments must be at most %d pictures of at most %d KiB together, each a JPEG as picture is, with its time as in 22:08:21.4", db.LookMoments, maxMoments>>10)
	doneRule    = fmt.Sprintf("done must be at most %d lines, and each of them and problem at most %d KiB, with no NUL character", maxDone, maxLine>>10)
)

func badScreen(s *string) bool {
	return s != nil && (len(*s) > maxScreen || strings.ContainsRune(*s, 0))
}

// badPicture is whether a picture cannot be one of the window with these words.
// Its first bytes tell what it is: nothing here opens it.
func badPicture(p []byte, screen *string) bool {
	return len(p) > 0 && (noPicture(p) || screen == nil || *screen == "")
}

// noPicture is whether these bytes are no JPEG that a model is shown as it is.
func noPicture(p []byte) bool {
	is, err := jpeg.DecodeConfig(bytes.NewReader(p))
	return err != nil || len(p) > maxPicture || is.Width > maxSide || is.Height > maxSide ||
		patches(is.Width)*patches(is.Height) > maxPatches
}

// badMoments is whether some pictures cannot be of times before a look.
func badMoments(all []moment) bool {
	size := 0
	for _, m := range all {
		size += len(m.Picture)
	}
	return len(all) > db.LookMoments || size > maxMoments ||
		slices.ContainsFunc(all, func(m moment) bool { return !db.LookTime.MatchString(m.At) || noPicture(m.Picture) })
}

// patches is how many squares cover so many dots.
func patches(dots int) int { return (dots + patchSide - 1) / patchSide }

// orNone is nil for a picture of no bytes, as the store takes any other for one.
func orNone(p []byte) []byte {
	if len(p) == 0 {
		return nil
	}
	return p
}

// lookProblem is what is wrong with an answer to a look, or nothing.
func lookProblem(a lookAnswer) string {
	bad := func(line string) bool { return len(line) > maxLine || strings.ContainsRune(line, 0) }
	switch {
	case a.Still != "" && a.Still != db.LookWorking && a.Still != db.LookAsking:
		return "still must be working or asking, or left out with the answer"
	case a.Still != "" && (len(a.Done) > 0 || a.Screen != nil || len(a.Picture) > 0 || len(a.Moments) > 0):
		return "still comes with no more than a problem: the answer is sent once there is one"
	case badScreen(a.Screen):
		return screenRule
	case badPicture(a.Picture, a.Screen):
		return pictureRule
	case badMoments(a.Moments):
		return momentsRule
	case len(a.Done) > maxDone || slices.ContainsFunc(a.Done, bad) || bad(a.Problem):
		return doneRule
	}
	return ""
}

// look takes what this computer says to an agent's look: that its steps go on,
// that its person is asked something here first, with what holds them up, or what was done and the window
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
	var at []string
	var moments [][]byte
	for _, m := range req.Moments {
		at, moments = append(at, m.At), append(moments, m.Picture)
	}
	_, err := h.store.AnswerLook(r.Context(), db.AnswerLookParams{
		RunID: req.RunID, DeviceID: s.Device.ID, Look: look, State: state,
		Done: append([]string{}, req.Done...), Problem: req.Problem, Screen: req.Screen, Picture: orNone(req.Picture),
		MomentsAt: at, Moments: moments,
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

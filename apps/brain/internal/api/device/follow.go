package device

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

const (
	// answerPoll is how often a chat is read while an answer is written: its
	// person waits for each line of it.
	answerPoll = 50 * time.Millisecond
	// checkEvery is how often, at most, it is also asked whether the device
	// is still linked and the answer still being written.
	checkEvery = 500 * time.Millisecond
	// quietPoll is how often it is with nothing asked: what comes then is in
	// no hurry, and every linked device keeps such a stream open.
	quietPoll = 5 * time.Second
)

// maxStreams is how many streams one device may have open at once: one that
// listens, and one for each thing said that is still being answered. Each
// reads the store as long as it is open.
const maxStreams = 8

// streaming runs next, which answers with a stream, unless the device has as
// many open as it may. It is asked before anything is done: words that were
// said and could not be followed would look unsaid.
func (h *handler) streaming(next func(http.ResponseWriter, *http.Request, speaker)) func(http.ResponseWriter, *http.Request, speaker) {
	return func(w http.ResponseWriter, r *http.Request, s speaker) {
		h.mu.Lock()
		many := h.open[s.Device.ID] >= maxStreams
		if !many {
			h.open[s.Device.ID]++
		}
		h.mu.Unlock()
		if many {
			http.Error(w, "this device has too many streams open", http.StatusTooManyRequests)
			return
		}
		defer func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.open[s.Device.ID]--; h.open[s.Device.ID] == 0 {
				delete(h.open, s.Device.ID)
			}
		}()
		next(w, r, s)
	}
}

// chatFrom is a person's chat as one stream reads it.
type chatFrom struct {
	// session is the chat; uuid.Nil is one with nothing said in it yet,
	// looked for at each read.
	session uuid.UUID
	after   int64
	// opening is sent first: what became of the request the stream answers.
	opening stream.Event
	// until is the answer the stream is of, and ends with; nil never ends.
	until *db.StillAnsweringParams
}

// follow streams a chat to the device s spoke from: until the answer it is of
// is given, the device is signed out, or the client goes.
func (h *handler) follow(w http.ResponseWriter, r *http.Request, s speaker, from chatFrom) {
	ctx, end := api.UntilShutdown(r.Context())
	defer end()
	poll := h.quiet
	if from.until != nil {
		poll = h.answering
	}
	log := &chatLog{chatFrom: from, h: h, device: s.Device, end: end}
	// The client sees only a gap in the sequence, so it is said here.
	skip := func(env stream.Envelope, err error) {
		h.logger.WarnContext(ctx, "an event too long to send to a device was passed over",
			"device_id", s.Device.ID, "session_id", log.session, "seq", env.Seq, "error", err)
	}
	if err := (stream.Follower{Log: log, Poll: poll, OnSkip: skip}).Follow(w, r.WithContext(ctx), from.after); err != nil {
		h.logger.ErrorContext(ctx, "following a person's chat on a device", "device_id", s.Device.ID, "error", err)
	}
}

// chatLog is a person's chat as a stream.Log that ends. A stream.Follower
// follows until its request's context does, so that is how: end cancels it.
type chatLog struct {
	chatFrom
	h      *handler
	device db.Device
	end    context.CancelFunc
	// named is that who was at work when it began was said.
	named bool
	// checked is when it was last asked whether the device is still linked,
	// and whether the answer is still being written; zero to ask now.
	checked time.Time
	// last is that everything up to the end of the answer was sent.
	last bool
}

// errOver is a log that ended. The follower never reports it, as the context
// is over by then too.
var errOver = errors.New("the stream is over")

func (l *chatLog) Since(ctx context.Context, after int64, limit int) ([]stream.Envelope, error) {
	if l.last {
		return l.quit()
	}
	due, err := l.stillLinked(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return l.quit()
	}
	if err != nil {
		return nil, err
	}

	var out []stream.Envelope
	if l.opening != nil {
		// Numbered as what it follows, so a client that resumes from it
		// misses nothing.
		out = append(out, stream.Envelope{Seq: after, At: time.Now(), Event: l.opening})
		l.opening = nil
	}
	found, err := l.find(ctx)
	if err != nil {
		return out, err
	}
	if !l.named {
		var runs []db.ListRunsUnderWayRow
		if found {
			if runs, err = l.h.store.ListRunsUnderWay(ctx, db.ListRunsUnderWayParams{SessionID: l.session, After: after}); err != nil {
				return nil, err
			}
		}
		// With nothing asked it opens the stream though nobody is, and though
		// nothing was said in the chat yet: an app that loses its connection
		// before anything comes has to know from where to go on.
		if len(runs) > 0 || l.until == nil {
			out = append(out, stream.Envelope{Seq: max(after, 0), At: time.Now(), Event: custom("at_work", viewAtWork(runs))})
		}
		l.named = true
	}
	if !found {
		return out, nil
	}
	// Asked before the events are read: a run's last event is written with
	// its end, so an answer that is over here is all in what is read next.
	writing := true
	if l.until != nil && due {
		if writing, err = l.h.store.StillAnswering(ctx, *l.until); err != nil {
			return nil, err
		}
	}
	room := limit - len(out)
	envs, err := l.h.chats(l.session).Since(ctx, after, room)
	if err != nil {
		return nil, err
	}
	if err := l.tellsUnasked(ctx, envs); err != nil {
		return nil, err
	}
	out = append(out, envs...)
	switch l.last = !writing && len(envs) < room; {
	case l.last:
		// Said, as a stream that breaks off ends no differently.
		seq := after
		if len(out) > 0 {
			seq = out[len(out)-1].Seq
		}
		out = append(out, stream.Envelope{Seq: seq, At: time.Now(), Event: custom("over", struct{}{})})
	case !writing || slices.ContainsFunc(envs, stops):
		l.checked = time.Time{} // it may be over with this, which is asked next
	}
	return out, nil
}

// tellsUnasked adds to each step and look for a computer whether its person
// asked for that work. It is found out as the event is sent and not as it is
// written: a hand-over that a schedule's run sends to one at work changes it,
// and is stored before that run can read it.
func (l *chatLog) tellsUnasked(ctx context.Context, envs []stream.Envelope) error {
	known := map[string]bool{}
	for i, env := range envs {
		is, ok := env.Event.(stream.Custom)
		if !ok || is.Name != db.DeviceEvent {
			continue
		}
		unasked, met := known[env.RunID]
		if !met {
			run, err := uuid.Parse(env.RunID)
			if err != nil {
				return fmt.Errorf("the run of event %d: %w", env.Seq, err)
			}
			if unasked, err = l.h.store.RunUnasked(ctx, run); err != nil {
				return fmt.Errorf("whether anybody asked for run %s: %w", run, err)
			}
			known[env.RunID] = unasked
		}
		asks := map[string]json.RawMessage{}
		if err := json.Unmarshal(is.Value, &asks); err != nil {
			return fmt.Errorf("read what event %d asks: %w", env.Seq, err)
		}
		if asks == nil { // a null
			return fmt.Errorf("event %d asks nothing", env.Seq)
		}
		asks["unasked"] = json.RawMessage(strconv.FormatBool(unasked))
		envs[i].Event = custom(is.Name, asks)
	}
	return nil
}

// stillLinked asks whether the device is, where that is due again: with it is
// asked whether the answer is still being written. pgx.ErrNoRows is that it is
// not.
func (l *chatLog) stillLinked(ctx context.Context) (due bool, err error) {
	if time.Since(l.checked) < l.h.check {
		return false, nil
	}
	row, err := l.h.store.DeviceByKey(ctx, l.device.KeyHash)
	if err != nil {
		return true, err
	}
	l.h.see(ctx, row)
	l.checked = time.Now()
	return true, nil
}

// stops is whether a run ended with an event, or stopped for a person.
func stops(env stream.Envelope) bool {
	switch env.Event.(type) {
	case stream.RunFinished, stream.RunWaiting:
		return true
	}
	return false
}

// find is whether there is a chat to read, looking for one not begun yet.
func (l *chatLog) find(ctx context.Context) (bool, error) {
	if l.session != uuid.Nil {
		return true, nil
	}
	chat, err := l.h.store.DeviceChat(ctx, db.DeviceChatParams{ChannelID: l.device.ChannelID, UserID: l.device.UserID})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	l.session = chat.ID
	return err == nil, err
}

// quit ends the stream. That the answer is over is said before, if it is.
func (l *chatLog) quit() ([]stream.Envelope, error) {
	l.end()
	return nil, errOver
}

// custom is an event of the brain's own, for what the catalog has no kind of.
func custom(name string, v any) stream.Event {
	b, _ := json.Marshal(v) // plain fields, or JSON that was read before: never fails
	return stream.Custom{Name: name, Value: b}
}

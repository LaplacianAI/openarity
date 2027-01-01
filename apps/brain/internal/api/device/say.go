package device

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api/approvals"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// maxSaid is the most that may be said at once, in bytes: what a run may be
// asked.
const maxSaid = 100 << 10

// maxSay is the most of a request to say something: a form's, and a picture.
const maxSay = 1<<20 + maxPicture/3*4

// keyPattern is the key an app says something under.
var keyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// say delivers what a device's person said to each agent it calls, then
// answers with their chat, as it is written, until each of them has finished or
// asks something. Said again under its key it is the same message: nothing is
// stored or begun twice, which is how an app that lost its connection reads the
// rest. The chat is followed from after the last event the app saw, where it
// says which, and else from the message. An app that hears the chat on two
// streams misses nothing between them so.
func (h *handler) say(w http.ResponseWriter, r *http.Request, s speaker) {
	req, ok := readSay(w, r)
	if !ok {
		return
	}
	after, err := stream.Resume(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// A key is its person's: scoped to them, one person's never meets
	// another's message.
	external := s.Device.UserID.String() + ":" + req.Key
	before, err := h.said(r.Context(), s, external)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		h.fail(w, r, "failed to read what was said on a device", err)
		return
	case before.Text != req.Text || before.Unasked != req.Unasked:
		http.Error(w, "something else was said under this key: use a new one for each thing said", http.StatusConflict)
		return
	}
	bots, ok := h.called(w, r, s, req, before.ID)
	if !ok {
		return
	}

	open, names := delivered{To: make([]taken, 0, len(bots))}, make([]string, len(bots))
	for i, b := range bots {
		names[i] = gateway.CalledBy(b)
	}
	for _, b := range bots {
		got, err := h.inbox.DeliverOne(r.Context(), gateway.Channel{
			ID: s.Device.ChannelID, TeamID: s.Device.TeamID, BotID: &b.Bot.ID, AgentID: b.Bot.AgentID,
		}, gateway.Delivery{
			Inbound: gateway.Inbound{
				ExternalID: external,
				Author:     gateway.Author{Ref: s.Device.UserID.String(), DisplayName: s.PersonName},
				Session:    gateway.Session{Ref: s.Device.UserID.String(), Kind: gateway.SessionDirect},
				Text:       req.Text,
			},
			UserID: s.Device.UserID, Device: &s.Device.ID, Called: names, Notice: req.Notice, Unasked: req.Unasked, OnlyAtWork: req.OnlyAtWork, Computer: req.Computer.shown(),
		})
		if err != nil {
			// What an agent before this one began is stopped all the same.
			if err := h.store.StopSignedOutDevice(r.Context(), s.Device.ID); err != nil {
				h.logger.ErrorContext(r.Context(), "not all that goes on for a signed-out device was stopped", "device_id", s.Device.ID, "error", err)
			}
		}
		// The team, or the person, deleted since the key was read.
		if errors.Is(err, gateway.ErrTeamDeleted) || errors.Is(err, gateway.ErrSenderGone) {
			notLinked(w)
			return
		}
		if err != nil {
			h.fail(w, r, "failed to deliver what was said on a device", err)
			return
		}
		open.To = append(open.To, takenBy(b, got))
	}
	// The device may have been signed out since its key was read.
	if err := h.store.StopSignedOutDevice(r.Context(), s.Device.ID); err != nil {
		h.fail(w, r, "failed to stop what a signed-out device began", err)
		return
	}

	m, err := h.said(r.Context(), s, external)
	if err != nil {
		h.fail(w, r, "failed to read what was said on a device", err)
		return
	}
	open.MessageID = m.ID
	if after == stream.Start {
		after = seqOf(m)
	}
	h.follow(w, r, s, chatFrom{
		session: m.SessionID, after: after, opening: custom("delivered", open),
		until: &db.StillAnsweringParams{MessageID: &m.ID},
	})
}

// said is what was said under a key.
func (h *handler) said(ctx context.Context, s speaker, external string) (db.Message, error) {
	return h.store.GetMessageByExternalID(ctx, db.GetMessageByExternalIDParams{ChannelID: s.Device.ChannelID, ExternalID: external})
}

// readSay reads what was said: some text, no NUL, no more than a run may be
// asked, and a key.
func readSay(w http.ResponseWriter, r *http.Request) (sayRequest, bool) {
	var req sayRequest
	if !api.DecodeJSONWithin(w, r, &req, maxSay) {
		return req, false
	}
	problem := ""
	switch {
	case strings.TrimSpace(req.Text) == "":
		problem = "text must say something"
	case len(req.Text) > maxSaid:
		problem = "text must be at most 100 KiB"
	case strings.ContainsRune(req.Text, 0):
		problem = "text must not contain a NUL character"
	case !keyPattern.MatchString(req.Key):
		problem = "key must be 1 to 64 letters, digits, - or _"
	case req.Computer != nil && badScreen(&req.Computer.Screen):
		problem = screenRule
	case req.Computer != nil && badPicture(req.Computer.Picture, &req.Computer.Screen):
		problem = pictureRule
	case req.Notice && req.BotID == nil:
		problem = "a notice is for one bot: bot_id must say which"
	case req.OnlyAtWork && !req.Notice:
		problem = "only_at_work is of a notice alone: what a person says is answered"
	case req.Unasked && !req.Notice:
		problem = "unasked is of a notice alone: what a person says is asked for"
	case req.Unasked && req.OnlyAtWork:
		problem = "unasked has work go on, and only_at_work begins none: say one of them"
	default:
		return req, true
	}
	http.Error(w, problem, http.StatusBadRequest)
	return req, false
}

// called is who the words are for: the bot the app names, else whoever they
// call (gateway.SpokenTo), or, where they call nobody, whom the app says they are
// said to, or whom their person is talking with. before is the message, where the
// words were said already.
func (h *handler) called(w http.ResponseWriter, r *http.Request, s speaker, req sayRequest, before uuid.UUID) ([]db.ListDeviceBotsRow, bool) {
	rows, err := h.store.ListDeviceBots(r.Context(), []uuid.UUID{s.Device.ChannelID})
	if err != nil {
		h.fail(w, r, "failed to list who answers on a device", err)
		return nil, false
	}
	var wanted []db.ListDeviceBotsRow
	if req.BotID != nil {
		wanted = slices.DeleteFunc(rows, func(b db.ListDeviceBotsRow) bool { return b.Bot.ID != *req.BotID })
	} else {
		var said *uuid.UUID
		for _, b := range rows {
			if req.With != nil && b.Bot.ID == *req.With {
				said = b.Bot.AgentID
			}
		}
		with, err := h.talksWith(r.Context(), s, before, said)
		if err != nil {
			h.fail(w, r, "failed to read whom a person talks with on a device", err)
			return nil, false
		}
		wanted = gateway.SpokenTo(rows, req.Text, with)
	}
	// Two names of one agent, both called, are one agent asked once.
	var out []db.ListDeviceBotsRow
	for _, b := range wanted {
		if !slices.ContainsFunc(out, func(o db.ListDeviceBotsRow) bool {
			return o.Bot.AgentID != nil && b.Bot.AgentID != nil && *o.Bot.AgentID == *b.Bot.AgentID
		}) {
			out = append(out, b)
		}
	}
	if len(out) == 0 {
		http.Error(w, "nobody on the team's app is called that", http.StatusUnprocessableEntity)
		return nil, false
	}
	return out, true
}

// talksWith is the agent that words which call nobody are for, nil for none: with,
// where the app says so, else whom their person is talking with. Words said before
// went to someone then, and by now neither matters: it would hear them as
// something new.
func (h *handler) talksWith(ctx context.Context, s speaker, before uuid.UUID, with *uuid.UUID) (*uuid.UUID, error) {
	agent, err := h.store.DeviceMessageAsked(ctx, before)
	if errors.Is(err, pgx.ErrNoRows) { // it asked nobody, or was never said
		if with != nil {
			return with, nil
		}
		var chat db.DeviceChatRow
		if chat, err = h.store.DeviceChat(ctx, db.DeviceChatParams{ChannelID: s.Device.ChannelID, UserID: s.Device.UserID}); err == nil {
			agent, err = h.store.DeviceTalksWith(ctx, chat.ID)
		}
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil //nolint:nilnil // nobody, which is no error
	}
	return &agent, err
}

func takenBy(b db.ListDeviceBotsRow, got gateway.Delivered) taken {
	out := taken{BotID: b.Bot.ID, Agent: b.AgentName, Unanswered: got.Unanswered}
	switch {
	case got.Run != uuid.Nil:
		out.RunID = &got.Run
	case got.Steered != uuid.Nil:
		out.RunID, out.Steered, out.Answers = &got.Steered, true, got.Answers
	}
	return out
}

// seqOf is a message's place in its chat.
func seqOf(m db.Message) int64 {
	if m.SessionSeq == nil {
		return 0
	}
	return *m.SessionSeq
}

// decide answers a request an agent made of this device's person in their
// chat, then follows what the run does with it, as say does. The person
// answers here only what was asked of them, and only while their role may
// approve its own; anything else waits for an approver on the dashboard, as
// it does from a chat on any channel (gateway.answerTyped). The same answer
// again is the one they gave: an app that lost its connection says it again,
// after the last event it saw, to hear the rest.
func (h *handler) decide(w http.ResponseWriter, r *http.Request, s speaker) {
	id, err := uuid.Parse(r.PathValue("approvalID"))
	if err != nil {
		http.Error(w, "approval id must be a uuid", http.StatusBadRequest)
		return
	}
	var req decisionRequest
	if !api.DecodeJSON(w, r, &req) {
		return
	}
	if req.Approve == nil {
		http.Error(w, "approve is required: true or false", http.StatusBadRequest)
		return
	}
	after, err := stream.Resume(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	asked, err := h.store.DeviceApproval(r.Context(), db.DeviceApprovalParams{
		ID: id, ChannelID: s.Device.ChannelID, UserID: s.Device.UserID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		h.fail(w, r, "failed to read a request to answer", err)
		return
	}
	maySelf, err := h.store.MemberMay(r.Context(), db.MemberMayParams{
		TeamID: s.Device.TeamID, UserID: s.Device.UserID, Action: "approval:self",
	})
	if err != nil {
		h.fail(w, r, "failed to read whether a person may approve their own", err)
		return
	}

	got, err := h.decider.Decide(r.Context(), approvals.Answer{
		ApprovalID: id, TeamID: s.Device.TeamID, By: s.Device.UserID, Approve: *req.Approve,
		Reason: req.Reason, Via: "channel", MaySelf: maySelf,
	})
	switch {
	case errors.Is(err, approvals.ErrNotAllowed):
		http.Error(w, "this one waits for an approver, who answers it on the dashboard", http.StatusForbidden)
		return
	case errors.Is(err, approvals.ErrNotPending) && answeredSo(got, s.Device.UserID, *req.Approve):
		// The answer they gave already, here or on the dashboard: the rest
		// follows, as it does after the first.
	case errors.Is(err, approvals.ErrNotPending):
		http.Error(w, "this request is answered already", http.StatusConflict)
		return
	case errors.Is(err, pgx.ErrNoRows): // its run went since it was read
		http.Error(w, "not found", http.StatusNotFound)
		return
	case errors.Is(err, approvals.ErrExpired):
		http.Error(w, "this request expired before it was answered", http.StatusConflict)
		return
	case errors.Is(err, approvals.ErrAnswererGone):
		notLinked(w)
		return
	case err != nil && got.ID == uuid.Nil:
		h.fail(w, r, "failed to answer a request", err)
		return
	case err != nil:
		// Answered and recorded; only handing the run back failed, and the
		// sweep starts it within a minute.
		h.logger.WarnContext(r.Context(), "answered from a device, but the run was not handed back; the sweep will start it",
			"approval_id", got.ID, "error", err)
	}
	if after == stream.Start {
		after = asked.EventSeq
	}
	h.follow(w, r, s, chatFrom{
		session: asked.SessionID, after: after,
		opening: custom("decided", decided{ApprovalID: id, Approved: *req.Approve}),
		until:   &db.StillAnsweringParams{RunID: &got.RootRunID},
	})
}

// answeredSo is whether a request was answered by who, and with this.
func answeredSo(a db.Approval, who uuid.UUID, approve bool) bool {
	with := "denied"
	if approve {
		with = "approved"
	}
	return a.Status == with && a.DecidedBy != nil && *a.DecidedBy == who
}

// events is the person's chat as it goes on, for as long as the device
// listens: what comes with nothing asked from here, a schedule's answer or
// one that comes late. It starts after the last event the device saw
// (Last-Event-ID, or after), else with the next one.
func (h *handler) events(w http.ResponseWriter, r *http.Request, s speaker) {
	after, err := stream.Resume(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	from := chatFrom{after: after}
	chat, err := h.store.DeviceChat(r.Context(), db.DeviceChatParams{ChannelID: s.Device.ChannelID, UserID: s.Device.UserID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// Nothing said yet: the chat is looked for again at each read.
	case err != nil:
		h.fail(w, r, "failed to read a person's chat", err)
		return
	default:
		from.session = chat.ID
		if after == stream.Start {
			from.after = chat.EventSeq
		}
	}
	h.follow(w, r, s, from)
}

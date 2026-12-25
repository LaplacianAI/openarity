package channels

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/authz"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/names"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

func (h *handler) channelInTeam(w http.ResponseWriter, r *http.Request) (db.Channel, bool) {
	u := api.Caller(r)

	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return db.Channel{}, false
	}

	channelID, err := uuid.Parse(r.PathValue("channelID"))
	if err != nil {
		http.Error(w, "channel id must be a uuid", http.StatusBadRequest)
		return db.Channel{}, false
	}

	row, err := h.store.GetChannel(r.Context(), channelID)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "not found", http.StatusNotFound)
		return db.Channel{}, false
	}
	if err != nil {
		api.Fail(w, h.logger, u, "failed to read channel", err)
		return db.Channel{}, false
	}

	if row.TeamID != teamID {
		http.Error(w, "not found", http.StatusNotFound)
		return db.Channel{}, false
	}

	return row, true
}

func (h *handler) listPending(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)

	channel, ok := h.channelInTeam(w, r)
	if !ok {
		return
	}

	limit, ok := api.Limit(w, r)
	if !ok {
		return
	}

	params := db.ListPendingSendersParams{ChannelID: channel.ID, PageSize: limit + 1}
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		var c pendingCursor
		if !api.DecodeCursor(w, raw, &c) {
			return
		}
		params.UseCursor = true
		params.AfterFirstSeen = c.FirstSeen
		params.AfterRef = c.Ref
	}

	rows, err := h.store.ListPendingSenders(r.Context(), params)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to list pending senders", err)
		return
	}

	page, err := api.MapPage(rows, limit,
		func(row db.PendingSender) any {
			return pendingCursor{FirstSeen: row.FirstSeen, Ref: row.SenderRef}
		},
		func(row db.PendingSender) pendingSender {
			return pendingSender{
				SenderRef:  row.SenderRef,
				SenderName: row.SenderName,
				SeenCount:  row.SeenCount,
				FirstSeen:  row.FirstSeen,
				LastSeen:   row.LastSeen,
			}
		},
	)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to page pending senders", err)
		return
	}

	api.WriteJSON(w, h.logger, http.StatusOK, page)
}

func (h *handler) listTeamPending(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)

	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}

	limit, ok := api.Limit(w, r)
	if !ok {
		return
	}

	params := db.ListTeamPendingSendersParams{TeamID: teamID, PageSize: limit + 1}
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		var c teamPendingCursor
		if !api.DecodeCursor(w, raw, &c) {
			return
		}
		params.UseCursor = true
		params.AfterFirstSeen = c.FirstSeen
		params.AfterChannelID = c.Channel
		params.AfterRef = c.Ref
	}

	rows, err := h.store.ListTeamPendingSenders(r.Context(), params)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to list the team's pending senders", err)
		return
	}

	page, err := api.MapPage(rows, limit,
		func(row db.ListTeamPendingSendersRow) any {
			p := row.PendingSender
			return teamPendingCursor{FirstSeen: p.FirstSeen, Channel: p.ChannelID, Ref: p.SenderRef}
		},
		func(row db.ListTeamPendingSendersRow) teamPendingSender {
			p := row.PendingSender
			return teamPendingSender{
				pendingSender: pendingSender{
					SenderRef:  p.SenderRef,
					SenderName: p.SenderName,
					SeenCount:  p.SeenCount,
					FirstSeen:  p.FirstSeen,
					LastSeen:   p.LastSeen,
				},
				ChannelID:       p.ChannelID,
				ChannelName:     row.ChannelName,
				ChannelProvider: row.ChannelProvider,
			}
		},
	)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to page the team's pending senders", err)
		return
	}

	api.WriteJSON(w, h.logger, http.StatusOK, page)
}

func (h *handler) listSenders(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)

	channel, ok := h.channelInTeam(w, r)
	if !ok {
		return
	}

	limit, ok := api.Limit(w, r)
	if !ok {
		return
	}

	params := db.ListChannelSendersParams{ChannelID: channel.ID, PageSize: limit + 1}
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		var c senderCursor
		if !api.DecodeCursor(w, raw, &c) {
			return
		}
		params.UseCursor = true
		params.AfterCreatedAt = c.CreatedAt
		params.AfterRef = c.Ref
	}

	rows, err := h.store.ListChannelSenders(r.Context(), params)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to list senders", err)
		return
	}

	page, err := api.MapPage(rows, limit,
		func(row db.ListChannelSendersRow) any {
			return senderCursor{CreatedAt: row.ChannelSender.CreatedAt, Ref: row.ChannelSender.SenderRef}
		},
		func(row db.ListChannelSendersRow) channelSender {
			cs := row.ChannelSender
			var email, subject *string
			if !row.ChannelUser {
				email, subject = row.UserEmail, &row.UserSubject
			}
			return channelSender{
				Email: email, Subject: subject,
				SenderRef:   cs.SenderRef,
				UserID:      cs.UserID,
				CreatedAt:   cs.CreatedAt,
				Name:        first(row.UserName, row.UserEmail),
				Role:        first(row.Role),
				ChannelUser: row.ChannelUser,
				LastSpokeAt: row.LastSpokeAt,
			}
		},
	)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to page senders", err)
		return
	}

	api.WriteJSON(w, h.logger, http.StatusOK, page)
}

func (h *handler) approve(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)

	channel, ok := h.channelInTeam(w, r)
	if !ok {
		return
	}
	if db.ReadLive(channel.Provider) {
		// Who writes there is someone of the team, known by their sign-in or
		// by their device's key.
		http.Error(w, "nobody writes to this channel from outside, so there is no sender to let in", http.StatusConflict)
		return
	}

	var req approveRequest
	if !api.DecodeJSON(w, r, &req) {
		return
	}

	ref, ok := senderRef(w, req.SenderRef)
	if !ok {
		return
	}

	switch {
	case req.New != nil && req.UserID != uuid.Nil:
		http.Error(w, "give user_id or new, not both", http.StatusBadRequest)
		return
	case req.New != nil:
		h.approveNew(w, r, u, channel, ref, *req.New)
		return
	case req.UserID == uuid.Nil:
		http.Error(w, "user_id is required, or new to let the sender in as someone new", http.StatusBadRequest)
		return
	}

	role, err := h.store.FindTeamMember(r.Context(), db.FindTeamMemberParams{
		TeamID: channel.TeamID, UserID: req.UserID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "that user is not in this team", http.StatusBadRequest)
		return
	}
	if err != nil {
		api.Fail(w, h.logger, u, "failed to check team membership", err)
		return
	}
	if !h.covers(w, r, u, channel.TeamID, role) {
		return
	}
	// Approving a ref already bound to somebody else takes it from them, so
	// the caller must cover whoever holds it now as well.
	holder, ok := h.coversHolder(w, r, u, channel, ref, &req.UserID)
	if !ok {
		return
	}
	// An account is let in as the caller on the caller's word alone, and what
	// agents know of it, now or later, is then theirs to read and delete
	// (/me/memories): so only for one who may read it anyway. One already
	// theirs is let in again as it is.
	mayReadAll := func(ctx context.Context) (bool, error) {
		return h.authz.Can(ctx, u, api.ReadEveryConversation, authz.Resource{TeamID: channel.TeamID})
	}
	if req.UserID == u.ID && (holder == nil || *holder != u.ID) {
		may, err := mayReadAll(r.Context())
		if err != nil {
			api.Fail(w, h.logger, u, "failed to check the caller's permissions", err)
			return
		}
		if !may {
			http.Error(w, errOwnWord, http.StatusForbidden)
			return
		}
	}

	// The write names the holder that was checked, so a binding moved since
	// is refused rather than taken from somebody nobody checked. A move may
	// carry the holder's own conversations to the new user: the store asks
	// mayReadAll in the transaction, and only then.
	approved, err := h.store.BindSender(r.Context(), db.ApproveSenderParams{
		ChannelID: channel.ID, SenderRef: ref, UserID: req.UserID, ExpectedHolder: holder,
	}, mayReadAll)
	if status, msg, ok := refusal(err); ok {
		http.Error(w, msg, status)
		return
	}
	if err != nil {
		api.Fail(w, h.logger, u, "failed to approve sender", err)
		return
	}
	if approved.Linked == 0 {
		http.Error(w, errMoved, http.StatusConflict)
		return
	}
	if approved.Admitted != 0 && h.kick != nil {
		if err := h.kick.KickNotice(r.Context(), approved.Admitted); err != nil {
			h.logger.Warn("failed to kick the admitted notice; the sweep sends it",
				"notice", approved.Admitted, "error", err)
		}
	}

	h.logger.Info("channel sender approved",
		"subject", u.Subject, "channel_id", channel.ID, "sender_ref", ref, "user_id", req.UserID)

	w.WriteHeader(http.StatusNoContent)
}

// approveNew lets a sender in as someone new: a user of their own, with the
// role asked for. The caller must hold every permission of that role, as for
// binding to a member who has it, and must cover whoever the sender speaks
// as now, since the sender is taken from them.
func (h *handler) approveNew(w http.ResponseWriter, r *http.Request, u *auth.User, channel db.Channel, ref string, n newSender) {
	role := strings.TrimSpace(n.Role)
	if role == "" {
		http.Error(w, "new.role is required", http.StatusBadRequest)
		return
	}
	if !h.covers(w, r, u, channel.TeamID, role) {
		return
	}
	holder, ok := h.coversHolder(w, r, u, channel, ref, nil)
	if !ok {
		return
	}
	name, ok := h.newSenderName(w, r, u, channel, ref, n.Name)
	if !ok {
		return
	}

	// The sender's own channel user, still in the team, is found again with
	// the role they have, which may be more than the one asked for: the
	// store reads it in the transaction and asks whether the caller may
	// grant it. No session:read_all is asked: the holder's history goes to
	// the user the same sender speaks as now (BindSenderAsNew).
	mayGrant := func(ctx context.Context, kept string) (bool, error) {
		return h.grants(ctx, u, channel.TeamID, kept)
	}
	approved, err := h.store.BindSenderAsNew(r.Context(), db.ApproveSenderAsNewParams{
		ChannelID: channel.ID, SenderRef: ref, Name: name, Role: role, ExpectedHolder: holder,
	}, mayGrant)
	if status, msg, ok := refusal(err); ok {
		http.Error(w, msg, status)
		return
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.ConstraintName == "team_members_role_fkey" {
		http.Error(w, "unknown role", http.StatusBadRequest)
		return
	}
	if err != nil {
		api.Fail(w, h.logger, u, "failed to approve sender", err)
		return
	}
	if approved.Linked == 0 {
		http.Error(w, errMoved, http.StatusConflict)
		return
	}
	if approved.Admitted != 0 && h.kick != nil {
		if err := h.kick.KickNotice(r.Context(), approved.Admitted); err != nil {
			h.logger.Warn("failed to kick the admitted notice; the sweep sends it",
				"notice", approved.Admitted, "error", err)
		}
	}

	h.logger.Info("channel sender approved as someone new",
		"subject", u.Subject, "channel_id", channel.ID, "sender_ref", ref, "user_id", approved.UserID, "role", role)

	w.WriteHeader(http.StatusNoContent)
}

// newSenderName is the name a channel user is given: the approver's, else
// the one the sender gave while waiting, else their ref.
func (h *handler) newSenderName(
	w http.ResponseWriter, r *http.Request, u *auth.User, channel db.Channel, ref, asked string,
) (string, bool) {
	if name := names.CleanName(asked); name != "" {
		return name, true
	}
	waiting, err := h.store.FindPendingSenderName(r.Context(), db.FindPendingSenderNameParams{ChannelID: channel.ID, SenderRef: ref})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		api.Fail(w, h.logger, u, "failed to read the waiting sender's name", err)
		return "", false
	}
	if name := names.CleanName(waiting); name != "" {
		return name, true
	}
	return names.CleanName(ref), true
}

func first(values ...*string) string {
	for _, v := range values {
		if v != nil && *v != "" {
			return *v
		}
	}
	return ""
}

// covers answers whether the caller holds every permission role grants in the
// team, and writes the refusal when they do not. sender:approve is apart from
// membership:write, so without this an approver could make a stranger speak
// as an admin. Asking Can, rather than comparing two roles, keeps a super
// admin and an operator's own roles right.
//
// A failed read is a 500, never a refusal: answering "you may not" for a
// database blip sends somebody to audit roles that were never wrong.
func (h *handler) covers(w http.ResponseWriter, r *http.Request, u *auth.User, team uuid.UUID, role string) bool {
	ok, err := h.grants(r.Context(), u, team, role)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to check the caller's permissions", err)
		return false
	}
	if !ok {
		http.Error(w, errMoreAccess, http.StatusForbidden)
	}
	return ok
}

// grants is whether the caller holds every permission role grants in the
// team: covers, without the answer written.
func (h *handler) grants(ctx context.Context, u *auth.User, team uuid.UUID, role string) (bool, error) {
	perms, err := h.store.ListRolePermissions(ctx, role)
	if err != nil {
		return false, fmt.Errorf("reading the role's permissions: %w", err)
	}
	for _, p := range perms {
		ok, err := h.authz.Can(ctx, u, authz.Action(p), authz.Resource{TeamID: team})
		if err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}

const errMoreAccess = "you may not let someone speak as a user with more access than yours"

const errOwnWord = "letting an account in as yourself shows you what agents know of it; ask someone who may read " +
	"every conversation in the team (session:read_all), such as an admin, to do it"

// refusal is how to answer a move the store refused: one that would carry
// someone's own conversations to a user the caller could not read them for,
// or keep a role the caller may not grant (403), or bring a name the new
// user already has (409, naming it; renaming one is the fix, so it differs
// from errMoved, where looking again is). ok is false for any other error.
func refusal(err error) (status int, msg string, ok bool) {
	var clash *store.NameClash
	switch {
	case errors.Is(err, store.ErrPrivateHistory):
		return http.StatusForbidden, err.Error() + "; only someone who may read every conversation in the team " +
			"(session:read_all), such as an admin, may move it", true
	case errors.Is(err, store.ErrRoleNotCovered):
		return http.StatusForbidden, errMoreAccess, true
	case errors.Is(err, store.ErrGone):
		return http.StatusConflict, errMoved, true
	case errors.As(err, &clash):
		return http.StatusConflict, clash.Error(), true
	}
	return 0, "", false
}

// errMoved is the 409 for a binding that changed between the check and the
// write: what was checked is no longer what would be changed.
const errMoved = "the sender's binding changed while this was being decided; look again and retry"

// coversHolder applies covers to whoever the ref is bound to now, unless that
// is keep (nil for nobody): removing a binding, or moving it to somebody
// else, takes it from them. A ref bound to nobody, or to somebody no longer in the team, holds
// nothing to protect.
//
// It returns the holder it read, nil for none, for the write to name: the
// check and the write are separate statements, and the write must refuse a
// binding that moved between them.
func (h *handler) coversHolder(
	w http.ResponseWriter, r *http.Request, u *auth.User, channel db.Channel, ref string, keep *uuid.UUID,
) (*uuid.UUID, bool) {
	holder, err := h.store.FindChannelSender(r.Context(), db.FindChannelSenderParams{
		ChannelID: channel.ID, SenderRef: ref,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, true
	}
	if err != nil {
		api.Fail(w, h.logger, u, "failed to read the sender's binding", err)
		return nil, false
	}
	if keep != nil && holder == *keep {
		return &holder, true
	}

	role, err := h.store.FindTeamMember(r.Context(), db.FindTeamMemberParams{
		TeamID: channel.TeamID, UserID: holder,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return &holder, true
	}
	if err != nil {
		api.Fail(w, h.logger, u, "failed to check team membership", err)
		return nil, false
	}
	return &holder, h.covers(w, r, u, channel.TeamID, role)
}

func (h *handler) removeSender(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)

	channel, ok := h.channelInTeam(w, r)
	if !ok {
		return
	}

	ref, ok := senderRef(w, r.URL.Query().Get("ref"))
	if !ok {
		return
	}

	holder, ok := h.coversHolder(w, r, u, channel, ref, nil)
	if !ok {
		return
	}

	removed, err := h.store.UnbindSender(r.Context(), db.RemoveSenderParams{
		ChannelID: channel.ID, SenderRef: ref, ExpectedHolder: holder,
	})
	if status, msg, ok := refusal(err); ok {
		http.Error(w, msg, status)
		return
	}
	if err != nil {
		api.Fail(w, h.logger, u, "failed to remove sender", err)
		return
	}
	if !removed {
		http.Error(w, errMoved, http.StatusConflict)
		return
	}

	h.logger.Info("channel sender removed",
		"subject", u.Subject, "channel_id", channel.ID, "sender_ref", ref)

	w.WriteHeader(http.StatusNoContent)
}

func senderRef(w http.ResponseWriter, raw string) (string, bool) {
	ref := strings.TrimSpace(raw)
	switch {
	case ref == "":
		http.Error(w, "sender_ref is required", http.StatusBadRequest)
		return "", false
	case utf8.RuneCountInString(ref) > gateway.SenderRefMax:
		http.Error(w, "sender_ref is too long", http.StatusBadRequest)
		return "", false
	}
	return ref, true
}

var _ = url.QueryEscape

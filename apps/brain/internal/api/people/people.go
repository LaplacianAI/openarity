// Package people serves a team's people: its members, each with their
// accounts on the team's channels and when they last spoke on one; and whoever
// is in its chats, let in or not (chats.go). A member is not stored apart: a
// person is a team member, an account is a channel sender, and what they said
// are their messages.
package people

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// The kinds a person may be asked by: how they came into the team.
const (
	// kindSignIn is a member who signs in of their own.
	kindSignIn = "signin"
	// kindChannel is one let in from a channel, who has no sign-in.
	kindChannel = "channel"
)

type Store interface {
	ListTeamPeople(ctx context.Context, arg db.ListTeamPeopleParams) ([]db.ListTeamPeopleRow, error)
	ListPeopleAccounts(ctx context.Context, arg db.ListPeopleAccountsParams) ([]db.ListPeopleAccountsRow, error)
	ListChatPeople(ctx context.Context, arg db.ListChatPeopleParams) ([]db.ListChatPeopleRow, error)
	GetChannel(ctx context.Context, id uuid.UUID) (db.Channel, error)
}

type handler struct {
	logger *slog.Logger
	store  Store
}

func New(logger *slog.Logger, s Store) *api.Router {
	h := &handler{logger: logger, store: s}

	r := api.NewRouter("/teams")
	r.Get("/{id}/people", h.list)
	r.Get("/{id}/chats/people", h.inChats)
	return r
}

// person is one of a team's people. Name is the name they go by, else their
// email; Email is null for one who has none, as a channel's people mostly
// are. LastSpokeAt is null for one who has said nothing on a channel.
type person struct {
	UserID      uuid.UUID  `json:"user_id"`
	Name        string     `json:"name"`
	Email       *string    `json:"email"`
	Role        string     `json:"role"`
	ChannelUser bool       `json:"channel_user"`
	Accounts    []account  `json:"accounts"`
	LastSpokeAt *time.Time `json:"last_spoke_at"`
}

// account is who a person is on one of the team's channels.
type account struct {
	ChannelID   uuid.UUID `json:"channel_id"`
	ChannelName string    `json:"channel_name"`
	Provider    string    `json:"provider"`
	SenderRef   string    `json:"sender_ref"`
}

type cursor struct {
	Name string    `json:"n"`
	ID   uuid.UUID `json:"i"`
}

func (h *handler) list(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)

	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}
	limit, ok := api.Limit(w, r)
	if !ok {
		return
	}
	params, ok := h.params(w, r, teamID, limit)
	if !ok {
		return
	}

	rows, err := h.store.ListTeamPeople(r.Context(), params)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to list people", err)
		return
	}
	// The row past the page only says there is another; its accounts are
	// the next page's to read.
	accounts, err := h.accounts(r.Context(), teamID, rows[:min(len(rows), int(limit))])
	if err != nil {
		api.Fail(w, h.logger, u, "failed to list people's accounts", err)
		return
	}

	page, err := api.MapPage(rows, limit,
		func(row db.ListTeamPeopleRow) any { return cursor{Name: row.SortName, ID: row.ID} },
		func(row db.ListTeamPeopleRow) person {
			return person{
				UserID:      row.ID,
				Name:        row.Name,
				Email:       nonEmpty(row.Email),
				Role:        row.Role,
				ChannelUser: row.ChannelUser,
				Accounts:    orEmpty(accounts[row.ID]),
				LastSpokeAt: row.LastSpokeAt,
			}
		},
	)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to page people", err)
		return
	}
	api.WriteJSON(w, h.logger, http.StatusOK, page)
}

// params reads the list's filters and cursor.
func (h *handler) params(w http.ResponseWriter, r *http.Request, teamID uuid.UUID, limit int32) (db.ListTeamPeopleParams, bool) {
	params := db.ListTeamPeopleParams{TeamID: teamID, PageSize: limit + 1}

	q, ok := api.Query(w, r)
	if !ok {
		return params, false
	}
	params.Q = q

	switch kind := r.URL.Query().Get("kind"); kind {
	case "":
	case kindSignIn, kindChannel:
		params.ChannelUsers = pgtype.Bool{Bool: kind == kindChannel, Valid: true}
	default:
		http.Error(w, `kind is "signin" or "channel"`, http.StatusBadRequest)
		return params, false
	}

	if raw := r.URL.Query().Get("channel"); raw != "" {
		id, ok := h.teamChannel(w, r, teamID, raw)
		if !ok {
			return params, false
		}
		params.ChannelID = &id
	}

	if raw := r.URL.Query().Get("cursor"); raw != "" {
		var c cursor
		if !api.DecodeCursor(w, raw, &c) {
			return params, false
		}
		params.UseCursor = true
		params.AfterName = c.Name
		params.AfterID = c.ID
	}
	return params, true
}

// teamChannel is the channel a list is narrowed to, which must be the
// team's: another team's answers as one that does not exist.
func (h *handler) teamChannel(w http.ResponseWriter, r *http.Request, teamID uuid.UUID, raw string) (uuid.UUID, bool) {
	id, err := uuid.Parse(raw)
	if err != nil {
		http.Error(w, "channel must be a channel's id", http.StatusBadRequest)
		return uuid.Nil, false
	}
	row, err := h.store.GetChannel(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && row.TeamID != teamID) {
		http.Error(w, "no such channel in this team", http.StatusNotFound)
		return uuid.Nil, false
	}
	if err != nil {
		api.Fail(w, h.logger, api.Caller(r), "failed to read channel", err)
		return uuid.Nil, false
	}
	return id, true
}

// accounts is each person's accounts on the team's channels, in one read
// for the page.
func (h *handler) accounts(ctx context.Context, teamID uuid.UUID, rows []db.ListTeamPeopleRow) (map[uuid.UUID][]account, error) {
	out := make(map[uuid.UUID][]account, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	got, err := h.store.ListPeopleAccounts(ctx, db.ListPeopleAccountsParams{TeamID: teamID, UserIds: ids})
	if err != nil {
		return nil, err
	}
	for _, a := range got {
		out[a.UserID] = append(out[a.UserID], account{
			ChannelID: a.ChannelID, ChannelName: a.ChannelName, Provider: a.Provider, SenderRef: a.SenderRef,
		})
	}
	return out, nil
}

// nonEmpty is s, or nil when there is nothing in it: an empty email is no
// email.
func nonEmpty(s *string) *string {
	if s == nil || *s == "" {
		return nil
	}
	return s
}

// orEmpty is a person with no account as [], not null.
func orEmpty(a []account) []account {
	if a == nil {
		return []account{}
	}
	return a
}

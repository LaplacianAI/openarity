// Package people serves a team's people: its members, each with their
// accounts on the team's channels and when they last spoke on one; and whoever
// is in its chats, let in or not (chats.go). A member is not stored apart: a
// person is a team member, an account is a channel sender, and what they said
// are their messages. The list of people adds who else is in the chats, and
// what agents know of each, for those who may read every conversation.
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
	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// The kinds a person may be asked by: how they came into the team.
const (
	// kindSignIn is a member who signs in of their own.
	kindSignIn = "signin"
	// kindChannel is one let in from a channel, who has no sign-in.
	kindChannel = "channel"
	// kindBot is another company's bot in a chat, let in or not.
	kindBot = "bot"
)

type Store interface {
	ListTeamPeople(ctx context.Context, arg db.ListTeamPeopleParams) ([]db.ListTeamPeopleRow, error)
	KnownOfTeamPeople(ctx context.Context, arg db.KnownOfTeamPeopleParams) ([]db.KnownOfTeamPeopleRow, error)
	ListPeopleAccounts(ctx context.Context, arg db.ListPeopleAccountsParams) ([]db.ListPeopleAccountsRow, error)
	ListChatPeople(ctx context.Context, arg db.ListChatPeopleParams) ([]db.ListChatPeopleRow, error)
	GetChannel(ctx context.Context, id uuid.UUID) (db.Channel, error)
}

type handler struct {
	logger *slog.Logger
	store  Store
	authz  api.Authorizer
	now    func() time.Time
}

func New(logger *slog.Logger, s Store, a api.Authorizer) *api.Router {
	h := &handler{logger: logger, store: s, authz: a, now: time.Now}

	r := api.NewRouter("/teams")
	r.Get("/{id}/people", h.list)
	r.Get("/{id}/chats/people", h.inChats)
	return r
}

// person is one of a team's people, or someone in its chats not let in, who
// has no UserID and no Role. Name is the name they go by, else their email;
// Email is null for one who has none, as a channel's people mostly are, and
// Subject, their sign-in id, for one who does not sign in. LastSpokeAt is null
// for one who has said nothing on a channel.
type person struct {
	UserID      *uuid.UUID `json:"user_id"`
	Name        string     `json:"name"`
	Email       *string    `json:"email"`
	Subject     *string    `json:"subject"`
	Role        *string    `json:"role"`
	ChannelUser bool       `json:"channel_user"`
	Accounts    []account  `json:"accounts"`
	LastSpokeAt *time.Time `json:"last_spoke_at"`
	// The rest is only for those who may read every conversation. PersonID is
	// one of their entries in the team's chats, null for one in none, and Bot
	// whether they are another company's.
	PersonID *uuid.UUID `json:"person_id"`
	Bot      bool       `json:"bot"`
	// Known is what agents learned of them; null for one in no chat, and for a
	// caller who may not know.
	Known *known `json:"known"`
}

// known is how many lines agents know of someone, and the newest.
type known struct {
	Total  int64  `json:"total"`
	Latest string `json:"latest"`
}

// account is who a person is on one of the team's channels. SenderRef is null
// for one not let in: it can be the phone number of someone who never wrote.
type account struct {
	ChannelID   uuid.UUID `json:"channel_id"`
	ChannelName string    `json:"channel_name"`
	Provider    string    `json:"provider"`
	SenderRef   *string   `json:"sender_ref"`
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
	shown := rows[:min(len(rows), int(limit))]
	accounts, err := h.accounts(r.Context(), teamID, shown)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to list people's accounts", err)
		return
	}
	learned := map[uuid.UUID]db.KnownOfTeamPeopleRow{}
	// What is known of someone is a memory, and takes reading those as well.
	mayKnow := params.Chats && api.Can(r, h.logger, h.authz, u, teamID, memory.ReadAction)
	if params.Chats {
		if learned, err = h.learned(r.Context(), teamID, shown); err != nil {
			api.Fail(w, h.logger, u, "failed to read what is known of people", err)
			return
		}
	}

	page, err := api.MapPage(rows, limit,
		func(row db.ListTeamPeopleRow) any { return cursor{Name: row.SortName, ID: row.ID} },
		func(row db.ListTeamPeopleRow) person {
			p := personOf(row, accounts[row.ID])
			if k, ok := learned[row.ID]; ok {
				p.PersonID, p.Bot = &k.PersonID, k.IsBot
				if mayKnow {
					p.Known = &known{Total: k.Total, Latest: k.Latest}
				}
			}
			return p
		},
	)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to page people", err)
		return
	}
	api.WriteJSON(w, h.logger, http.StatusOK, page)
}

// personOf is a row of the list with its accounts: someone not let in has the
// one the row is.
func personOf(row db.ListTeamPeopleRow, accounts []account) person {
	p := person{
		UserID: row.UserID, Name: row.Name, Email: nonEmpty(row.Email), Role: row.Role,
		ChannelUser: row.ChannelUser, Accounts: orEmpty(accounts), LastSpokeAt: row.LastSpokeAt,
	}
	if !row.ChannelUser {
		p.Subject = row.Subject
	}
	if row.UserID != nil {
		return p
	}
	if row.WroteAt.Unix() > 0 {
		p.LastSpokeAt = &row.WroteAt
	}
	if row.ChannelID != nil && row.ChannelName != nil && row.Provider != nil {
		p.Accounts = []account{{ChannelID: *row.ChannelID, ChannelName: *row.ChannelName, Provider: *row.Provider}}
	}
	return p
}

// learned is what agents know of each of a page's people who is in a chat.
func (h *handler) learned(ctx context.Context, teamID uuid.UUID, rows []db.ListTeamPeopleRow) (map[uuid.UUID]db.KnownOfTeamPeopleRow, error) {
	arg := db.KnownOfTeamPeopleParams{TeamID: teamID, Users: []uuid.UUID{}, People: []uuid.UUID{}, Today: memory.Today(h.now())}
	for _, row := range rows {
		if row.UserID != nil {
			arg.Users = append(arg.Users, row.ID)
		} else {
			arg.People = append(arg.People, row.ID)
		}
	}
	out := make(map[uuid.UUID]db.KnownOfTeamPeopleRow, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	got, err := h.store.KnownOfTeamPeople(ctx, arg)
	for _, k := range got {
		out[k.ID] = k
	}
	return out, err
}

// params reads the list's filters and cursor. Who else is in the team's chats
// is what a conversation says, so only those who may read every one are
// told, as in chats.go.
func (h *handler) params(w http.ResponseWriter, r *http.Request, teamID uuid.UUID, limit int32) (db.ListTeamPeopleParams, bool) {
	params := db.ListTeamPeopleParams{
		TeamID: teamID, PageSize: limit + 1,
		Chats: api.Can(r, h.logger, h.authz, api.Caller(r), teamID, api.ReadEveryConversation),
	}

	q, ok := api.Query(w, r)
	if !ok {
		return params, false
	}
	params.Q = q

	switch kind := r.URL.Query().Get("kind"); kind {
	case "":
	case kindSignIn, kindChannel:
		params.ChannelUsers = pgtype.Bool{Bool: kind == kindChannel, Valid: true}
	case kindBot:
		if !params.Chats {
			http.Error(w, "which bots are in the team's chats takes session:read_all", http.StatusForbidden)
			return params, false
		}
		params.Bots = true
	default:
		http.Error(w, `kind is "signin", "channel" or "bot"`, http.StatusBadRequest)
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
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		if row.UserID != nil {
			ids = append(ids, row.ID)
		}
	}
	got, err := h.store.ListPeopleAccounts(ctx, db.ListPeopleAccountsParams{TeamID: teamID, UserIds: ids})
	if err != nil {
		return nil, err
	}
	for _, a := range got {
		out[a.UserID] = append(out[a.UserID], account{
			ChannelID: a.ChannelID, ChannelName: a.ChannelName, Provider: a.Provider, SenderRef: &a.SenderRef,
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

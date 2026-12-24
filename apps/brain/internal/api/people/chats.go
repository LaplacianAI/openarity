package people

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// chatPerson is someone in one of the team's chats: a person in three chats is
// three. Name is what they go by there. AccountID is the same in every chat of
// one account, and never says what the account is, which on WhatsApp can be a
// phone number; UserID is who they were let in as, null for nobody yet.
type chatPerson struct {
	PersonID  uuid.UUID  `json:"person_id"`
	AccountID uuid.UUID  `json:"account_id"`
	UserID    *uuid.UUID `json:"user_id"`
	Name      string     `json:"name"`
	Title     string     `json:"title"`
	Bot       bool       `json:"bot"`
	// LastWroteAt is null for one the platform listed who has not written.
	LastWroteAt *time.Time `json:"last_wrote_at"`
	Left        bool       `json:"left"`
	ChatID      uuid.UUID  `json:"chat_id"`
	// Chat is what the platform calls the chat; null until it is read.
	Chat      *string   `json:"chat"`
	ChannelID uuid.UUID `json:"channel_id"`
	Channel   string    `json:"channel"`
	Provider  string    `json:"provider"`
}

// inChats lists who is in the team's chats. Which chats there are, and who is
// in them, is what a conversation says, so it takes reading every one
// (rbac.json).
func (h *handler) inChats(w http.ResponseWriter, r *http.Request) {
	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}
	limit, ok := api.Limit(w, r)
	if !ok {
		return
	}
	params := db.ListChatPeopleParams{TeamID: teamID, PageSize: limit + 1}
	if params.Q, ok = api.Query(w, r); !ok {
		return
	}
	if params.Called, ok = api.QueryText(w, r, "name"); !ok {
		return
	}
	if raw := r.URL.Query().Get("person"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			http.Error(w, "person must be a uuid, someone's person_id", http.StatusBadRequest)
			return
		}
		params.PersonID = &id
	}
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		var c cursor
		if !api.DecodeCursor(w, raw, &c) {
			return
		}
		params.UseCursor, params.AfterName, params.AfterID = true, c.Name, c.ID
	}

	rows, err := h.store.ListChatPeople(r.Context(), params)
	if err != nil {
		api.Fail(w, h.logger, api.Caller(r), "failed to list who is in chats", err)
		return
	}
	page, err := api.MapPage(rows, limit,
		func(row db.ListChatPeopleRow) any { return cursor{Name: row.SortName, ID: row.ID} },
		func(row db.ListChatPeopleRow) chatPerson {
			return chatPerson{
				PersonID: row.ID, AccountID: row.FirstID, UserID: row.UserID,
				Name: row.Name, Title: row.Title, Bot: row.IsBot, LastWroteAt: row.WroteAt, Left: row.HasLeft,
				ChatID: row.ChatID, Chat: nonEmpty(&row.Chat), ChannelID: row.ChannelID, Channel: row.Channel, Provider: row.Provider,
			}
		},
	)
	if err != nil {
		api.Fail(w, h.logger, api.Caller(r), "failed to page who is in chats", err)
		return
	}
	api.WriteJSON(w, h.logger, http.StatusOK, page)
}

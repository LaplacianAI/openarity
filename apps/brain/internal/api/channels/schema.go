package channels

import (
	"time"

	"github.com/google/uuid"
)

type channel struct {
	ID       uuid.UUID `json:"id"`
	TeamID   uuid.UUID `json:"team_id"`
	Provider string    `json:"provider"`
	Name     string    `json:"name"`
	HookURL  string    `json:"hook_url,omitempty"`
	// AgentID is the agent that answers it: its bot's, or a custom channel's
	// default. The dashboard channel has none: each conversation on it is
	// started with its own.
	AgentID  *uuid.UUID `json:"agent_id,omitempty"`
	ReplyURL string     `json:"reply_url,omitempty"`
	// CanReply is whether the channel's provider sends replies at all, so a
	// client offers reply_url only where it means something.
	CanReply bool `json:"can_reply"`
	// TakesReplyURL is whether replies go to an address the channel names.
	// Telegram replies in the chat itself, so it can reply and takes none.
	TakesReplyURL bool `json:"takes_reply_url"`
	// CanNotify is whether the provider tells a sender nobody has let in
	// that they are waiting, and later that they are in.
	CanNotify bool `json:"can_notify"`
	// NotifyStrangers is whether this channel does; false where it cannot.
	NotifyStrangers bool `json:"notify_strangers"`
	// CanShowEvents is whether the provider sends a run's steps, so a client
	// offers reply_mode only where it means something.
	CanShowEvents bool `json:"can_show_events"`
	// ReplyMode is what the conversation is sent while a run works: "final",
	// its answer alone, or "events", each step and then the answer. Always
	// "final" where the provider cannot show events.
	ReplyMode string `json:"reply_mode"`
	// CanPair is whether the channel's number is linked by pairing, as a
	// WhatsApp number is, so a client offers it only there.
	CanPair bool `json:"can_pair"`
	// AnswersIn is where it answers: "everywhere" (direct chats, and groups
	// where it is mentioned), "groups" or "direct".
	AnswersIn string `json:"answers_in"`
	// CanTriggerWord is whether the channel can be called by a word, as a
	// linked WhatsApp number can, so a client offers it only there.
	CanTriggerWord bool `json:"can_trigger_word"`
	// TriggerWord is the word a message must hold to ask the channel, such
	// as @Fduv; null is none.
	TriggerWord *string `json:"trigger_word"`
	// TakesFastModel is whether the channel has computers to work, as the team's
	// app has, so a client offers fast_model only there.
	TakesFastModel bool `json:"takes_fast_model"`
	// FastModel is the model that does the quick steps on people's computers
	// before the agent is asked; null is none.
	FastModel *string `json:"fast_model"`
}

// listedChannel is a row of the channels list: the channel, and how recently
// it was used, counted by the session rule.
type listedChannel struct {
	channel
	LastMessageAt *time.Time `json:"last_message_at"`
	Sessions24h   int64      `json:"sessions_24h"`
	// BotCount is how many bots it has; BotAgents the agents of its first
	// three, oldest first.
	BotCount  int64    `json:"bot_count"`
	BotAgents []string `json:"bot_agents"`
}

type createRequest struct {
	Provider string `json:"provider"`
	Name     string `json:"name"`

	SigningSecret *string `json:"signing_secret,omitempty"`
	ReplyURL      *string `json:"reply_url,omitempty"`
	// Credentials are the keys the provider asks a person for, such as a
	// Telegram bot_token. They go to the secret store and are never shown.
	Credentials map[string]string `json:"credentials,omitempty"`
	// AnswersIn and NotifyStrangers are as on an update; left out, a channel
	// answers everywhere and tells strangers where its provider can.
	AnswersIn       *string `json:"answers_in,omitempty"`
	NotifyStrangers *bool   `json:"notify_strangers,omitempty"`
	TriggerWord     *string `json:"trigger_word,omitempty"`
	// AgentID is the agent that answers: the channel's bot's, or a custom
	// channel's default. Required: every channel names one.
	AgentID *uuid.UUID `json:"agent_id,omitempty"`
}

// updateRequest changes what it names and nothing else.
type updateRequest struct {
	// Name renames the channel, by the rules it was connected with.
	Name            *string        `json:"name"`
	ReplyURL        nullableString `json:"reply_url"`
	NotifyStrangers *bool          `json:"notify_strangers"`
	ReplyMode       *string        `json:"reply_mode"`
	AnswersIn       *string        `json:"answers_in"`
	// TriggerWord sets the word; "" takes it away.
	TriggerWord *string `json:"trigger_word"`
	// AgentID gives the channel another agent to answer it: its bot's, or a
	// custom channel's default, an agent of the team. Absent or null keeps it.
	AgentID *uuid.UUID `json:"agent_id"`
	// FastModel names the fast model; null or "" takes it away.
	FastModel nullableString `json:"fast_model"`
}

// empty is whether the edit sends nothing to change.
func (r updateRequest) empty() bool {
	return r.Name == nil && !r.ReplyURL.Set && r.NotifyStrangers == nil && r.ReplyMode == nil && r.AnswersIn == nil &&
		r.TriggerWord == nil && r.AgentID == nil && !r.FastModel.Set
}

type created struct {
	channel
	SigningSecret string `json:"signing_secret,omitempty"`
	// Connected is whether the brain pointed the provider at the channel
	// itself, so there is no step left for the person.
	Connected bool `json:"connected"`
	// Warnings is what the person should know about how the provider's
	// account is set up, such as a Telegram bot whose privacy mode hides
	// group messages. The channel is made either way.
	Warnings []string `json:"warnings,omitempty"`
}

type channelCursor struct {
	CreatedAt time.Time `json:"c"`
	ID        uuid.UUID `json:"i"`
}

type pendingSender struct {
	SenderRef  string    `json:"sender_ref"`
	SenderName string    `json:"sender_name"`
	SeenCount  int32     `json:"seen_count"`
	FirstSeen  time.Time `json:"first_seen"`
	LastSeen   time.Time `json:"last_seen"`
}

type teamPendingSender struct {
	pendingSender
	ChannelID       uuid.UUID `json:"channel_id"`
	ChannelName     string    `json:"channel_name"`
	ChannelProvider string    `json:"channel_provider"`
}

type channelSender struct {
	SenderRef string    `json:"sender_ref"`
	UserID    uuid.UUID `json:"user_id"`
	CreatedAt time.Time `json:"created_at"`
	// Who the sender speaks as: the user's name or email, their role in the
	// team (empty once they have left it), and whether they are a channel
	// user of their own.
	Name        string `json:"name"`
	Role        string `json:"role"`
	ChannelUser bool   `json:"channel_user"`
	// Email and Subject are whose account it is, as a name is its owner's to
	// choose; null for a channel user, who has neither.
	Email   *string `json:"email"`
	Subject *string `json:"subject"`
	// LastSpokeAt is when the user last said something on this channel;
	// null when they have not.
	LastSpokeAt *time.Time `json:"last_spoke_at"`
}

type approveRequest struct {
	SenderRef string    `json:"sender_ref"`
	UserID    uuid.UUID `json:"user_id"`
	// New lets the sender in as someone new, with a user of their own, in
	// place of UserID.
	New *newSender `json:"new"`
}

type newSender struct {
	Role string `json:"role"`
	Name string `json:"name"`
}

type pendingCursor struct {
	FirstSeen time.Time `json:"f"`
	Ref       string    `json:"r"`
}

type teamPendingCursor struct {
	FirstSeen time.Time `json:"f"`
	Channel   uuid.UUID `json:"c"`
	Ref       string    `json:"r"`
}

type senderCursor struct {
	CreatedAt time.Time `json:"c"`
	Ref       string    `json:"r"`
}

// pairRequest asks for the channel's number to be linked: by a QR to scan,
// or by a code WhatsApp sends for the number given.
type pairRequest struct {
	Method string  `json:"method"`
	Phone  *string `json:"phone,omitempty"`
}

// pairing is what linking a number shows. QR is the text to draw as a QR
// code, which changes about every 20 seconds; Code is typed on the phone.
// Held is whether a role holds the channel now: without one, nothing pairs.
type pairing struct {
	State     string     `json:"state"`
	Method    string     `json:"method,omitempty"`
	QR        string     `json:"qr,omitempty"`
	Code      string     `json:"code,omitempty"`
	Phone     string     `json:"phone,omitempty"`
	Error     string     `json:"error,omitempty"`
	Held      bool       `json:"held"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
	// SharedWith are the other channels linked to this number; set, every
	// channel on it answers only by its word.
	SharedWith []sharer `json:"shared_with,omitempty"`
	// NeedsTriggerWord is a channel on a shared number that answers nothing
	// until it and every other has a word of its own.
	NeedsTriggerWord bool `json:"needs_trigger_word,omitempty"`
}

// sharer is another channel on this channel's number.
type sharer struct {
	ChannelID   uuid.UUID `json:"channel_id"`
	TeamID      uuid.UUID `json:"team_id"`
	Name        string    `json:"name"`
	TriggerWord string    `json:"trigger_word"`
	// Editable is whether the caller may set its word.
	Editable bool `json:"editable"`
}

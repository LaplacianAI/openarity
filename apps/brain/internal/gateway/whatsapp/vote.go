package whatsapp

import (
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

// VoteText is what a vote reads as in the conversation.
const VoteText = "Voted in the poll"

// MapVote turns a poll vote the linked device received into an Inbound that
// carries the vote as an Answer, or false for one that is not kept: a vote
// that chose nothing (a retracted choice), one in a broadcast list or a
// channel, and the owner's own when the device does not know its number.
//
// hashes are the SHA-256 of each option chosen, as the holder decrypted
// them: decrypting needs the client, so it is not done here. replyID is the
// reply whose surface the poll asks, which the holder read from the poll's
// message, or "" for any other poll. A vote on a surface is a Choice naming it, its
// options by hash. Any other is an Answer naming no request: the gateway
// finds it by hashing the options of those waiting in the conversation. The
// gateway decides whether the voter may answer either; nothing here
// authorises. The vote lands in the session the chat's messages do, by the
// same rules as Map.
func MapVote(m *events.Message, self Self, hashes [][]byte, replyID string) (gateway.Inbound, bool) {
	if m == nil || len(hashes) == 0 {
		return gateway.Inbound{}, false
	}
	own := m.Info.IsFromMe
	if own && self.PN.IsEmpty() {
		return gateway.Inbound{}, false
	}
	chat := m.Info.Chat
	switch chat.Server {
	case types.BroadcastServer, types.NewsletterServer:
		return gateway.Inbound{}, false
	}
	toSelf := own && !m.Info.IsGroup && self.is(chat)
	author := phoneFirst(m.Info.Sender, m.Info.SenderAlt)
	if own {
		author = self.PN
	}
	in := gateway.Inbound{
		ExternalID: m.Info.ID,
		Author:     gateway.Author{Ref: author.String(), DisplayName: m.Info.PushName},
		SentAt:     m.Info.Timestamp,
		ToSelf:     toSelf,
		Session:    place(m, author, own, toSelf),
	}
	if replyID != "" {
		// The gateway writes what was chosen; Text is ignored.
		in.Choice = &gateway.Choice{Surface: replyID, Hashes: hashes}
		return in, true
	}
	in.Text, in.Answer = VoteText, &gateway.Answer{Hashes: hashes}
	return in, true
}

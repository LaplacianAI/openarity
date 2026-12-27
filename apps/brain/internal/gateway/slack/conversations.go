package slack

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

// A schedule may answer its maker in the bot's direct messages with them, or
// post at a channel's top level. Both are looked up when the schedule is
// made, as the bot sees them, so a refusal reaches the person making it
// rather than a reply that is given up later.

// DirectRequest opens, or finds, the bot's direct conversation with user:
// conversations.open, which needs the im:write scope.
func (provider) DirectRequest(creds gateway.Credentials, user string) (gateway.OutboundRequest, error) {
	token := creds.Get(KeyBotToken)
	if token == "" {
		return gateway.OutboundRequest{}, errors.New("slack: no bot token")
	}
	if !userPattern.MatchString(user) {
		return gateway.OutboundRequest{}, fmt.Errorf("slack: %q is not a Slack user", user)
	}
	req := form(token, "conversations.open", url.Values{"users": {user}})
	req.Accepted = nil // DirectRef reads the answer, refusals included
	return req, nil
}

// DirectRef reads conversations.open's answer into the conversation's id. A no
// it would give again is a Refusal.
func (provider) DirectRef(body []byte) (string, error) {
	var a struct {
		OK      bool   `json:"ok"`
		Error   string `json:"error"`
		Channel struct {
			ID string `json:"id"`
		} `json:"channel"`
	}
	if err := json.Unmarshal(body, &a); err != nil {
		return "", errors.New("the answer Slack gave could not be read")
	}
	switch {
	case !a.OK && a.Error == "missing_scope":
		return "", &gateway.Refusal{Msg: "the Slack app needs the im:write scope to message you directly: " +
			"add it under OAuth & Permissions, then Reinstall to Workspace"}
	case !a.OK && a.Error == "user_not_found":
		return "", &gateway.Refusal{Msg: "slack does not know you on this workspace"}
	case !a.OK:
		return "", no(a.Error, body)
	case !channelPattern.MatchString(a.Channel.ID):
		return "", errors.New("slack opened a conversation with no id")
	}
	return a.Channel.ID, nil
}

// ChannelRequest asks about a channel as the bot sees it: conversations.info.
func (provider) ChannelRequest(creds gateway.Credentials, ref string) (gateway.OutboundRequest, error) {
	token := creds.Get(KeyBotToken)
	if token == "" {
		return gateway.OutboundRequest{}, errors.New("slack: no bot token")
	}
	if !channelPattern.MatchString(ref) || ref[0] == 'D' {
		return gateway.OutboundRequest{}, fmt.Errorf("%q is not a Slack channel id, such as C0123ABCD", ref)
	}
	req := form(token, "conversations.info", url.Values{"channel": {ref}})
	req.Accepted = nil // ChannelName reads the answer, refusals included
	return req, nil
}

// channelInfo is conversations.info's answer.
type channelInfo struct {
	OK      bool   `json:"ok"`
	Error   string `json:"error"`
	Channel struct {
		Name       string `json:"name"`
		IsMember   bool   `json:"is_member"`
		IsArchived bool   `json:"is_archived"`
		IsIM       bool   `json:"is_im"`
		IsMpIM     bool   `json:"is_mpim"`
	} `json:"channel"`
}

// InChatRequest asks about a conversation's channel as the bot sees it: a
// thread has the apps of the channel it is in.
func (p provider) InChatRequest(creds gateway.Credentials, conversation string) (gateway.OutboundRequest, error) {
	channel, _, err := target(conversation)
	if err != nil {
		return gateway.OutboundRequest{}, err
	}
	return p.ChannelRequest(creds, channel)
}

// InChat reads conversations.info's answer. Slack tells a bot of a private
// channel it is not in that there is none; a group chat is shown only to
// those in it, and needs mpim:read. A no it would give again is a Refusal.
func (provider) InChat(body []byte) (bool, error) {
	var a channelInfo
	if err := json.Unmarshal(body, &a); err != nil {
		return false, errors.New("the answer Slack gave could not be read")
	}
	switch {
	case a.OK:
		return a.Channel.IsMember || a.Channel.IsMpIM, nil
	case a.Error == "channel_not_found":
		return false, nil
	}
	return false, no(a.Error, body)
}

// passing is what Slack says of its own trouble, which may be gone a moment
// later. Only these are listed: a person is waiting for a lookup, and any
// other no, one Slack adds later too, is better read than tried again for ever.
var passing = []string{
	"ratelimited", "rate_limited", "internal_error", "fatal_error", "service_unavailable",
	"request_timeout", "team_added_to_org", "org_login_required",
}

// no is a lookup's answer that says no, as an error: a Refusal unless it may
// pass. A post is held to final instead, as nobody waits for it.
func no(code string, body []byte) error {
	said, _, err := refused(body)
	if err != nil {
		return err
	}
	if code == "" || slices.Contains(passing, code) {
		return errors.New(said)
	}
	return &gateway.Refusal{Msg: said}
}

// ChannelName reads conversations.info's answer: a channel the bot is in, by
// name. One it is not in would refuse every post. A no it would give again is
// a Refusal.
func (provider) ChannelName(body []byte) (string, error) {
	var a channelInfo
	if err := json.Unmarshal(body, &a); err != nil {
		return "", errors.New("the answer Slack gave could not be read")
	}
	switch {
	case !a.OK && a.Error == "channel_not_found":
		return "", &gateway.Refusal{Msg: "slack knows no such channel, or the app is not in it: invite the app to the channel first"}
	case !a.OK && a.Error == "missing_scope":
		return "", &gateway.Refusal{Msg: "the Slack app may not read that channel: it needs channels:read for a public one, " +
			"groups:read for a private one"}
	case !a.OK:
		return "", no(a.Error, body)
	case a.Channel.IsIM, a.Channel.IsMpIM:
		return "", &gateway.Refusal{Msg: "that is a direct message, not a channel"}
	case a.Channel.IsArchived:
		return "", &gateway.Refusal{Msg: "that channel is archived"}
	case !a.Channel.IsMember:
		return "", &gateway.Refusal{Msg: "the app is not in that channel: invite it first, with /invite"}
	}
	return a.Channel.Name, nil
}

// channelsPerPage is how many channels one conversations.list call asks for.
const channelsPerPage = "200"

// ListRequest asks for one page of the workspace's channels, public and
// private, archived left out: conversations.list, which needs channels:read
// and groups:read. A private channel is listed only if the bot is in it.
func (provider) ListRequest(creds gateway.Credentials, cursor string) (gateway.OutboundRequest, error) {
	token := creds.Get(KeyBotToken)
	if token == "" {
		return gateway.OutboundRequest{}, errors.New("slack: no bot token")
	}
	v := url.Values{"types": {"public_channel,private_channel"}, "exclude_archived": {"true"}, "limit": {channelsPerPage}}
	if cursor != "" {
		v.Set("cursor", cursor)
	}
	req := form(token, "conversations.list", v)
	req.Accepted = nil // ListPage reads the answer, refusals included
	return req, nil
}

// ListPage reads one page of conversations.list.
func (provider) ListPage(body []byte) ([]gateway.PlatformChannel, string, error) {
	var a struct {
		OK       bool   `json:"ok"`
		Error    string `json:"error"`
		Channels []struct {
			ID         string `json:"id"`
			Name       string `json:"name"`
			IsPrivate  bool   `json:"is_private"`
			IsMember   bool   `json:"is_member"`
			IsArchived bool   `json:"is_archived"`
			NumMembers int    `json:"num_members"`
		} `json:"channels"`
		Meta struct {
			Next string `json:"next_cursor"`
		} `json:"response_metadata"`
	}
	if err := json.Unmarshal(body, &a); err != nil {
		return nil, "", errors.New("the answer Slack gave could not be read")
	}
	switch {
	case !a.OK && a.Error == "missing_scope":
		return nil, "", errors.New("the Slack app needs the channels:read and groups:read scopes to list channels: " +
			"add them under OAuth & Permissions, then Reinstall to Workspace")
	case !a.OK:
		return nil, "", fmt.Errorf("slack would not list the channels: %s", clip(a.Error))
	}
	out := make([]gateway.PlatformChannel, 0, len(a.Channels))
	for _, c := range a.Channels {
		if c.IsArchived || !channelPattern.MatchString(c.ID) {
			continue
		}
		out = append(out, gateway.PlatformChannel{
			Ref: c.ID, Name: c.Name, Private: c.IsPrivate, Member: c.IsMember, Members: c.NumMembers,
		})
	}
	return out, a.Meta.Next, nil
}

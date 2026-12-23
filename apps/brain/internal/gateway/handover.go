package gateway

import (
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A hand-over is an agent's post that tags another agent of the team in the
// same conversation: "@Ledger send the reminders". The tagged agent takes it
// up there, caught up, as its own bot. Which names are tags, the chain, its
// limit and its stop are decided here and in the runtime, the same for every
// channel; a channel says only what it alone can: whether an agent can
// answer in one of its conversations, and how a mention is written on it.

// Handover is what a channel says about hand-overs in its conversations. A
// platform adapter's provider implements it to hand over at all: one that
// does not is a channel whose agents are only mentioned. The dashboard's is
// DashboardHandover, as the dashboard has no adapter. providertest checks
// every provider that implements it.
type Handover interface {
	// CanHandTo is whether an agent can answer in a conversation of kind
	// kind, given what the brain knows of the agent's bot on this channel:
	// nil when it has none here. A refusal says why, in words the tagging
	// agent is told. Which bot it is, its Ref and Trigger, never changes
	// whether it can: who can take work is asked once for all of them
	// (Takers). providertest checks it.
	CanHandTo(kind SessionKind, bot *HandoverBot) (ok bool, reason string)
	// Mention is how m is written in a message on this channel: the
	// platform's own mention where it has one, else the plain @name.
	Mention(m OutMention) string
}

// HandoverBot is what the brain knows of the bot an agent answers through on
// a channel: its own user on the platform (bots.bot_ref, empty until known),
// its trigger word on a shared number, and whether the platform has
// delivered a message of this conversation through it.
type HandoverBot struct {
	Ref     string
	Trigger string
	InChat  bool
}

// MentionKind is who a mention names: one of the team's agents, through its
// bot, or a person with an account on the channel.
type MentionKind string

const (
	MentionBot    MentionKind = "bot"
	MentionPerson MentionKind = "person"
)

// OutMention is a name an agent wrote as @Name, matched to who it names:
// Ref is the bot's own user on the platform, or the person's account
// (channel_senders.sender_ref), or what the chat names them by where that is
// another (chat_people.mention_ref); Trigger a bot's word, where it has one;
// Name as the agent wrote it.
type OutMention struct {
	Kind    MentionKind
	Ref     string
	Trigger string
	Name    string
}

// Plain is a mention written as its name alone, for a channel with no
// mentions of its own, or one whose ref is not known.
func (m OutMention) Plain() string { return "@" + m.Name }

// HandsOverInChats is the rule of a channel whose agents answer through bots
// (Slack, Telegram, WhatsApp): an agent can be handed to in a group or a
// thread where its bot is. A direct chat is one bot's alone.
func HandsOverInChats(kind SessionKind, bot *HandoverBot) (bool, string) {
	switch {
	case bot == nil:
		return false, "it has no bot in this channel"
	case kind == SessionDirect:
		return false, "this is a direct chat, so it is not in it"
	case !bot.InChat:
		return false, "its bot is not in this chat"
	}
	return true, ""
}

// HandsOverAnywhere is the rule of a channel with no bots, whose replies
// name the agent that wrote them (custom, the dashboard): any agent of the
// team can answer in any of its conversations.
func HandsOverAnywhere(SessionKind, *HandoverBot) (bool, string) { return true, "" }

// DashboardProvider is the channel every team has for the conversations
// people hold on the dashboard. It has no adapter.
const DashboardProvider = "dashboard"

// DashboardHandover is the dashboard's channel: any agent of the team can
// answer in one of its conversations, and a mention is its plain name, which
// the dashboard draws as a mark on the post.
type DashboardHandover struct{}

func (DashboardHandover) CanHandTo(kind SessionKind, bot *HandoverBot) (bool, string) {
	return HandsOverAnywhere(kind, bot)
}

func (DashboardHandover) Mention(m OutMention) string { return m.Plain() }

// AtNames are the @Names text holds, once each, in order: an @ with no
// letter, digit or _ right before it (an email is no one), then a name of
// letters, digits, _, - and . that does not end in a dot ("@Ledger." names
// Ledger). Matching them to agents and people is the caller's.
func AtNames(text string) []string {
	var out []string
	seen := map[string]bool{}
	eachAtName(text, nil, func(_, _ int, name string) {
		if k := strings.ToLower(name); !seen[k] {
			seen[k] = true
			out = append(out, name)
		}
	})
	return out
}

// WriteMentions is text with each @Name that names someone in by (by its
// name in any case, one of several words too) written as that one's mention,
// in one pass; any other @Name stays as written.
func WriteMentions(text string, by map[string]string) string {
	if len(by) == 0 {
		return text
	}
	var b strings.Builder
	last := 0
	eachAtName(text, slices.Collect(maps.Keys(by)), func(start, end int, name string) {
		if written, ok := by[strings.ToLower(name)]; ok {
			b.WriteString(text[last:start])
			b.WriteString(written)
			last = end
		}
	})
	b.WriteString(text[last:])
	return b.String()
}

// writesAt is whether text holds name as an @Name.
func writesAt(text, name string) bool {
	found := false
	eachAtName(text, []string{name}, func(_, _ int, at string) { found = found || strings.EqualFold(at, name) })
	return found
}

// eachAtName calls f with each @Name in text: where it starts (the @) and
// ends, and the name: the longest of known that is there, whatever it is made
// of, else a run of a name's characters. Inside a code span, "`@Ledger`", it is text, as code
// is shown as written.
func eachAtName(text string, known []string, f func(start, end int, name string)) {
	inCode := false
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		switch {
		case r == '`':
			inCode = !inCode
			i += size
			continue
		case r != '@' || inCode:
			i += size
			continue
		}
		if i > 0 {
			prev, _ := utf8.DecodeLastRuneInString(text[:i])
			if nameRune(prev) {
				i += size
				continue
			}
		}
		if n := longestAt(text[i+size:], known); n > 0 {
			end := i + size + n
			f(i, end, text[i+size:end])
			i = end
			continue
		}
		end := i + size
		for end < len(text) {
			r, s := utf8.DecodeRuneInString(text[end:])
			if !nameRune(r) && r != '-' && r != '.' {
				break
			}
			end += s
		}
		for end > i+size && (text[end-1] == '.' || text[end-1] == '-') {
			end--
		}
		if end > i+size {
			f(i, end, text[i+size:end])
		}
		i = end
	}
}

// longestAt is how many bytes at the start of text the longest of names takes,
// in any case and ending where a word does; 0 for none.
func longestAt(text string, names []string) int {
	best := 0
	for _, name := range names {
		end, left := 0, utf8.RuneCountInString(name)
		for end < len(text) && left > 0 {
			_, size := utf8.DecodeRuneInString(text[end:])
			end, left = end+size, left-1
		}
		if left > 0 || end <= best || !strings.EqualFold(text[:end], name) {
			continue
		}
		if next, _ := utf8.DecodeRuneInString(text[end:]); end < len(text) && nameRune(next) {
			continue
		}
		best = end
	}
	return best
}

func nameRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

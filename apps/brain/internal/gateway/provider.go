package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/brain/internal/approval"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

const (
	KeySigning     = "signing_secret"
	KeyVerifyToken = "verify_token"
)

type WebhookRequest struct {
	Suffix     string
	Method     string
	Header     http.Header
	Query      url.Values
	Body       []byte
	ReceivedAt time.Time
}

type Route struct {
	Method string
	Suffix string
}

type Credentials map[string]string

func (c Credentials) Get(key string) string { return c[key] }

type Provider interface {
	Name() string
	Routes() []Route
	Keys() []string
	Verify(req WebhookRequest, creds Credentials) error
	Parse(req WebhookRequest, creds Credentials) (Result, error)
}

type Fetcher interface {
	FetchAttachment(
		ctx context.Context, req WebhookRequest, ref string, creds Credentials,
	) ([]byte, error)
}

// Downloader fetches a file the provider holds rather than one sent in the
// delivery. It builds each request and the gateway sends it, with the reply
// client (public addresses and the operator's MCP_PRIVATE_NETWORKS, no
// redirect), so the adapter still holds no client:
// the first request from the ref, each next from the answer before, until
// one is final and its answer is the file.
type Downloader interface {
	DownloadRequest(ref string, prev []byte, creds Credentials) (req OutboundRequest, final bool, err error)
}

// Budgeted is a provider that gives its files longer than the defaults, which
// are sized to the shortest ack window, Slack's three seconds. A provider
// whose webhook waits for its answer may take longer; one that does not must
// not, or it loses the message to save a file.
type Budgeted interface {
	FetchBudget() (perFile, total time.Duration)
}

// Replier sends a run's answer back to the conversation it came from. It is
// beside Provider rather than on it: a provider with nowhere to post back has
// no honest implementation, and a stub returning nil would read as sent.
//
// Reply is called again for the same Outbound when an attempt fails or its
// result is lost, so a provider passes out.ID along for the receiver to drop
// a repeat by.
type Replier interface {
	// Reply is pure. A long reply is several requests, sent in order, and
	// the same inputs must split the same way, so a retry resumes where it
	// stopped rather than sending a part twice.
	Reply(ch Channel, out Outbound, creds Credentials, at time.Time) ([]OutboundRequest, error)
}

// Setup completes a channel's credentials from the provider's own API when
// the channel is connected: Telegram's bot id and username, from getMe.
type Setup interface {
	// Supplied is the keys a person gives when connecting the channel.
	Supplied() []string
	SetupRequest(supplied Credentials) (OutboundRequest, error)
	// Complete reads the answer and returns the keys to store beside
	// what was supplied, and anything the person should know about how
	// the account is set up: Telegram's privacy mode. An error here
	// refuses the channel; a warning does not.
	Complete(status int, body []byte) (Credentials, []string, error)
}

// Identity is who a bot's credentials say it is: its own user on the
// platform, to find its mentions and drop its echoes, and the account it is
// in, a Slack workspace, which a channel holds one of. Either is empty where
// the platform has none.
type Identity struct {
	Bot     string
	Account string
}

// Identifier is a Setup that can say who a bot is from what Complete
// returned, before only the provider's own Keys are kept.
type Identifier interface {
	Identity(completed Credentials) Identity
}

// Connector is a provider that can be told where to post: Telegram's
// setWebhook. The channels API points it at a bot when the bot is added (a
// channel's first bot when the channel is connected) or given a new token,
// and lets it go when the bot or its channel is deleted, so a person never
// runs the step by hand. Pure like Reply: it builds the requests and reads the
// answers; the brain sends them.
type Connector interface {
	ConnectRequest(hookURL string, creds Credentials) (OutboundRequest, error)
	DisconnectRequest(creds Credentials) (OutboundRequest, error)
	// Answered reads the provider's answer to either request.
	Answered(status int, body []byte) error
}

// URLReplier is a Replier that posts to an address its channel names, the
// reply URL, rather than into the conversation through the provider's own
// API. Only for these does a channel take a reply URL.
type URLReplier interface {
	Replier
	RepliesToURL()
}

// EventReplier is a Replier that also sends a run's steps, each a reply of
// kind "event" in the conversation, when its channel's reply_mode is events.
// Only for these does a channel take that mode.
type EventReplier interface {
	Replier
	RepliesWithEvents()
}

// FileReplier is a Replier that also sends a file a run handed its person,
// a reply of kind "file" with Outbound.File set. Only on these channels is
// a run given send_file. Its own package builds the file message, as it
// parses its webhooks: around the file, as a Stream the sender fills, so
// Reply stays pure and the file is never held. MaxFile is the most its
// platform takes, in bytes; a larger file is refused before it is queued.
type FileReplier interface {
	Replier
	RepliesWithFiles()
	MaxFile() int64
}

// PictureReplier is a FileReplier whose chat shows a chart's picture as a
// picture: the run's show then sends one before the chart's words. A
// provider that does not say so is sent none, whatever files it takes, as
// custom is: its receiver could not tell a picture from a file a run sent.
type PictureReplier interface {
	FileReplier
	ShowsPictures()
}

// WholeFiles is a FileReplier that builds its file message from the file's
// bytes, in OutFile.Data, rather than around a Stream: custom, whose
// signature covers the whole body. Its MaxFile bounds what is held.
type WholeFiles interface {
	FileReplier
	WholeFiles()
}

// FileUploader is a FileReplier whose platform takes a file in steps, each
// built from the answers before it: Slack's upload address, then the bytes,
// then the share. FileRequest is pure, like Reply: the step is len(answers),
// and every answer is passed, as a late step can need an early one's.
type FileUploader interface {
	FileReplier
	FileRequest(ch Channel, out Outbound, creds Credentials, answers [][]byte) (req OutboundRequest, final bool, err error)
}

// SecretIssuer is a provider whose platform issues the signing secret, as
// Slack's app settings do. The brain cannot generate one for it: a delivery
// is signed with the platform's, so a channel is refused without it.
type SecretIssuer interface {
	IssuesSigningSecret()
}

// Socket is a provider that holds a connection to its platform instead of
// taking webhooks: WhatsApp's linked device. Nothing arrives over HTTP to
// verify, so it declares no routes and need declare no keys; its messages
// reach the inbox from the process holding the connection, which also sends
// its channels' replies and notices through a Poster of its own. The worker's
// sender leaves those alone.
type Socket interface {
	HoldsConnection()
}

// Live is a provider whose chats are read on their stream as they are
// written: the team's app. What is said reaches the inbox through the API,
// and nothing is posted, so it declares no routes, keeps no secret and is no
// Replier. db.ReadLive says the same of a channel's row.
type Live interface {
	Provider
	ReadLive()
}

// Worded is a provider whose bots are words in a message: a linked number's
// on WhatsApp, and in the team's app the names people say.
type Worded interface {
	Provider
	CalledByWord()
}

// Notifier tells a sender nobody has let in where they stand, in the
// conversation they wrote in: that they are waiting, and later that they are
// in. Optional, like Replier. Notice is pure.
type Notifier interface {
	Notice(ch Channel, n Notice, creds Credentials) (OutboundRequest, error)
}

// DirectOpener opens a direct conversation between the bot and one person
// on the platform, for a schedule that answers its maker there: Slack's
// conversations.open. Pure like Reply: DirectRequest builds the request and
// DirectRef reads the answer into the session ref replies go to. A no it would
// give again is a *Refusal, said for a person and naming what the app lacks.
type DirectOpener interface {
	DirectRequest(creds Credentials, user string) (OutboundRequest, error)
	DirectRef(body []byte) (string, error)
}

// ChannelFinder looks up a channel on the platform as the bot sees it, for a
// schedule that posts at a channel's top level: Slack's conversations.info.
// ChannelName reads the answer: the channel's name, or, for a no it would give
// again, a *Refusal said for a person (the bot is not in it, or there is no
// such channel).
type ChannelFinder interface {
	ChannelRequest(creds Credentials, ref string) (OutboundRequest, error)
	ChannelName(body []byte) (string, error)
}

// PresenceAsker asks the platform whether a bot is in a conversation, for a
// hand-over to an agent whose bot has been sent nothing of it yet: Slack's
// conversations.info, Telegram's getChatMember. Pure like Reply, and asked
// with the credentials of the bot it is about. InChat reads the answer: an
// error is an answer that does not say.
type PresenceAsker interface {
	InChatRequest(creds Credentials, conversation string) (OutboundRequest, error)
	InChat(body []byte) (bool, error)
}

// ChatNamer is a provider whose conversations are in chats people share, so
// the brain keeps who is in each: a Slack thread is in its channel, a
// Telegram topic in its group. ChatOf is the chat a group's or a thread's
// conversation is in.
type ChatNamer interface {
	ChatOf(conversation string) string
}

// ChatPerson is one person or bot in a chat, as its platform says. Ref is
// their account, the same as Author.Ref on what they write; MentionRef what a
// mention names them by where that is not Ref. Named is whether the answer
// said who they are, and not only that they are there. Gone is an account no
// longer in use.
type ChatPerson struct {
	Ref        string
	MentionRef string
	Name       string
	Title      string
	Bot        bool
	Named      bool
	Gone       bool
}

// PeopleLister asks the platform who is in a chat, as a bot in it: Slack's
// conversations.members, Telegram's getChatAdministrators. Pure like Reply.
// People reads the answer: everyone is whether it listed all of them.
type PeopleLister interface {
	ChatNamer
	PeopleRequest(creds Credentials, chat string) (OutboundRequest, error)
	People(body []byte) (people []ChatPerson, everyone bool, err error)
}

// ChatListing is who is in a chat, as its platform says. Everyone is whether
// that is all of them. Name is what the chat is called, where the list says it.
type ChatListing struct {
	People   []ChatPerson
	Everyone bool
	Name     string
}

// PersonAsker asks the platform who one account is, for a PeopleLister whose
// list gives accounts alone: Slack's users.info. Pure like Reply.
type PersonAsker interface {
	PersonRequest(creds Credentials, ref string) (OutboundRequest, error)
	Person(body []byte) (ChatPerson, error)
}

// ChatNameAsker asks the platform what a chat is called, for a PeopleLister
// whose list does not say: Slack's conversations.info, Telegram's getChat.
// Pure like Reply. ChatName is the name as a person there sees it, with
// whatever the platform writes before one ("#finance"), or GroupMessage.
type ChatNameAsker interface {
	ChatNameRequest(creds Credentials, chat string) (OutboundRequest, error)
	ChatName(body []byte) (string, error)
}

// GroupMessage is what a chat between a few people that has no name of its own
// is called: Slack's group message.
const GroupMessage = "a group message"

// ErrGroupMessage is a platform that will not say who is in a group message,
// which the app is not meant to be let read.
var ErrGroupMessage = errors.New("the platform does not say who is in " + GroupMessage)

// MissingScopes is a platform that will not say who is in a chat until the
// channel's app is given Scopes. Said is its refusal.
type MissingScopes struct {
	Scopes []string
	Said   error
}

func (m *MissingScopes) Error() string { return m.Said.Error() }
func (m *MissingScopes) Unwrap() error { return m.Said }

// AnswersUnnamed is a provider where someone an agent asked in a thread
// answers it with their next message there, naming nobody (Receiver.wasAsked): Slack.
// Not one where a reply to the agent's message reaches it already, or whose
// group is one long conversation, where the next message may be about
// anything.
type AnswersUnnamed interface {
	AnswersUnnamed()
}

// A PlatformChannel is a channel as its platform lists it.
type PlatformChannel struct {
	Ref     string
	Name    string
	Private bool
	// Member is whether the bot is in it, so it may post there.
	Member  bool
	Members int
}

// ChannelLister lists a workspace's channels a page at a time, for a person
// picking where a schedule posts: Slack's conversations.list. Pure like
// Reply. ListPage reads one answer into its channels and the cursor of the
// next page, empty on the last; a refusal is said for a person.
type ChannelLister interface {
	ChannelFinder
	ListRequest(creds Credentials, cursor string) (OutboundRequest, error)
	ListPage(body []byte) (channels []PlatformChannel, next string, err error)
}

type NoticeKind string

const (
	NoticeWaiting  NoticeKind = "waiting"
	NoticeAdmitted NoticeKind = "admitted"
)

// Notice is one notice, as a provider needs it. The brain owns the words: the
// provider names the sender, in its own way, before Text.
type Notice struct {
	// ID is the same on every attempt to send this notice.
	ID      string
	Kind    NoticeKind
	Session Session
	// InReplyTo is the provider's id for the message it answers; empty quotes
	// nothing.
	InReplyTo string
	Sender    Author
	Text      string
}

// NoticeText is what a notice says after the sender's name.
func NoticeText(k NoticeKind) string {
	switch k {
	case NoticeWaiting:
		return "I can't answer you yet: someone on the team has to let you in first. I'll tell you here when they have."
	case NoticeAdmitted:
		return "you're in. Send your message again and I'll answer it."
	default:
		return ""
	}
}

type OutboundRequest struct {
	// Method is POST when empty, which every reply is.
	Method string
	URL    string
	Header http.Header
	Body   []byte
	// Accepted reads a 2xx answer, for a provider that says no inside one:
	// Slack answers 200 with "ok": false. It is called only on a 2xx, with
	// at most the first 64 KiB of the body, and an error is the request
	// failing. Nil takes every 2xx as done.
	Accepted func(status int, body []byte) error
	// StatusDrawn, on a status row's first request, is the provider saying
	// it drew Outbound.Status whole, not the row's own line alone: only then
	// are the rows queued after it sent with it.
	StatusDrawn bool
	// Refused reads an answer that is not a 2xx, for a provider whose
	// platform says why in its body: Telegram's 400 for a message that can
	// no longer be edited. It is called with at most the first 64 KiB of the
	// body; nil is the request succeeding after all, and nil Refused fails
	// every one.
	Refused func(status int, body []byte) error
	// Posted reads, from the same answer, where the message landed, for a
	// platform whose post can be answered in its own thread: Slack's
	// "<channel>:<ts>". The sender keeps it on the reply as posted_ref, for
	// the first part only. Nil, or an empty result, keeps nothing.
	Posted func(body []byte) string
	// Stream, when set, is a file sent after Body, then Tail: the body is
	// Body ‖ the file ‖ Tail, read as it is sent.
	Stream *Stream
}

// Stream is a file in a request's body. The provider sets Size and Tail, as
// Reply is pure; the sender sets Open, which reads the file from the store.
type Stream struct {
	Size int64
	Tail []byte
	Open func(ctx context.Context) (io.ReadCloser, error)
}

// Length is the whole body's: Body, the file and Tail.
func (r OutboundRequest) Length() int64 {
	n := int64(len(r.Body))
	if r.Stream != nil {
		n += r.Stream.Size + int64(len(r.Stream.Tail))
	}
	return n
}

// Outbound is one reply, as a provider needs it.
type Outbound struct {
	// ID is the same on every attempt to send this reply.
	ID string
	// Session is the conversation it goes to, as the provider named it.
	Session Session
	// InReplyTo is the provider's id for the message it answers. Empty when it
	// answers several that came in while the team was working.
	InReplyTo string
	// Agent is the agent that wrote it, and HandedOverBy the agent whose
	// post handed that agent the work; empty when nobody handed it over.
	// A platform that shows who wrote each message itself (custom) sends
	// them; one whose bots are the agents' needs neither.
	Agent        string
	HandedOverBy string
	// Kind is "answer", "apology" when the run failed, "event": one step
	// of a run still working, sent before its answer and quoting nothing,
	// "approval": a run asking its person, "notice": the brain's short
	// word on an answer given in the chat, "file": a file the run sent,
	// in File, with Text its name, or "queued": a run still waiting for a
	// free slot 5 s after its message, saying how many runs are ahead.
	Kind string
	Text string
	// File is a file reply's file, loaded for this attempt.
	File *OutFile
	// Prompt is an approval's requests, for the platform's buttons: those
	// with Ask set are its person's to answer here. Text already says how
	// to answer by typing, so a platform with no controls sends Text alone.
	Prompt *approval.Prompt
	// Notice is a notice's detail, for answering a tap where it was made.
	Notice *ReplyNotice
	// Surface is what a run showed, for a platform that draws it; Text
	// already says it in words, so a platform that draws nothing sends Text.
	Surface *Shown
	// Blocks is the brain's own message laid out, for a platform that
	// draws it: an approval (a header, the agent's words, each request's
	// line and arguments) or a delegate's words (its name, then them). Nil
	// for a message that is its Text alone. Text says the same in words.
	Blocks []surface.Block
	// Status, for a StatusEditor, is the run's status message this row is
	// drawn as, every line of it: the provider draws it in place of Text,
	// which is this row's line alone. Nil for every other reply.
	Status *Status
}

// Shown is a surface as a provider draws it: its blocks, in order, and the
// A2UI message for a client that draws the whole of it. A tap on its choice
// names it by Outbound.ID, in Choice.Surface.
type Shown struct {
	Blocks  []surface.Block
	Message json.RawMessage
	// By is the delegate whose surface it is, which Text names before its
	// words; empty for the run answering.
	By string
}

// OutFile is a file a run sent, as a platform sends it: its name, the type
// its bytes were sniffed as when it was kept, the line sent with it, and its
// size. Data is its bytes, for a WholeFiles provider only.
type OutFile struct {
	Name, MediaType, Caption string
	Size                     int64
	Data                     []byte
	// Picture is a PNG to be shown in the chat, not handed over to keep: the
	// picture of a chart a run showed. A platform that tells the two apart
	// sends it as its photo or image message.
	Picture bool
	// open reads the file from the store, for a request's Stream.
	open func(ctx context.Context) (io.ReadCloser, error)
}

// ReplyNotice is what a platform needs to send a notice the way the answer
// it is about was given.
type ReplyNotice struct {
	// Handle is the tap's, as the platform gave it in Answer.Handle: empty
	// for a typed reply, which is answered with Text in the conversation.
	Handle json.RawMessage `json:"handle,omitempty"`
	// Private is a word for the one person who tapped (only Sam can answer
	// this): Slack sends it ephemeral, Telegram as an alert, and a platform
	// that cannot, in the conversation.
	Private bool `json:"private,omitempty"`
	// Settled is a tap that decided its request: the prompt's controls are
	// replaced by Text, so an old prompt cannot be tapped again.
	Settled bool `json:"settled,omitempty"`
	// Form asks for the reason before declining: the request a form the
	// platform opens is for. Only for DeclineAsk.
	Form *approval.PromptRequest `json:"form,omitempty"`
	// Original is the reply a settling tap answered, as it was stored: a
	// platform that replaces the tapped message redraws it from this, never
	// from the words it hands back, which may have lost their line breaks.
	// Nil for a notice written before it was kept.
	Original *Settled `json:"original,omitempty"`
	// Standing is where each request of the prompt a tap settled stands as
	// it is stored: one over, by id, to its outcome (Approved: Bash.); one
	// absent still waits, and the prompt is redrawn with its buttons. Nil for
	// a notice written before it was kept, which settles the whole prompt.
	Standing map[string]string `json:"standing,omitempty"`
	// Drawn is Original read as the sender reads a reply: its blocks and
	// what it showed. Set as the notice is sent, never stored.
	Drawn *Outbound `json:"-"`
}

// Settled is a reply as it was stored: its kind, its words and its detail.
type Settled struct {
	Kind   string          `json:"kind"`
	Text   string          `json:"text"`
	Detail json.RawMessage `json:"detail,omitempty"`
}

// fileCaps is what a FileReplier does with a file: the most its platform
// takes, whether it is handed the bytes whole, and whether its chat is sent
// a chart's picture. A provider that sends no files has none of them.
type fileCaps struct {
	most            int64
	whole, pictures bool
}

type Registry struct {
	providers map[string]Provider
	repliers  map[string]Replier
	setups    map[string]Setup
	toURL     map[string]bool
	events    map[string]bool
	files     map[string]fileCaps
	uploaders map[string]FileUploader
	connects  map[string]Connector
	notifiers map[string]Notifier
	sockets   map[string]bool
	issuers   map[string]bool
	directs   map[string]DirectOpener
	finders   map[string]ChannelFinder
	presences map[string]PresenceAsker
	listers   map[string]ChannelLister
	editors   map[string]StatusEditor
	handovers map[string]Handover
	chats     map[string]ChatNamer
	people    map[string]PeopleLister
	persons   map[string]PersonAsker
	chatNames map[string]ChatNameAsker
	unnamed   map[string]bool
	worded    map[string]bool
	live      map[string]bool
}

func NewRegistry(providers ...Provider) (Registry, error) {
	reg := Registry{
		providers: map[string]Provider{}, repliers: map[string]Replier{}, setups: map[string]Setup{},
		toURL: map[string]bool{}, events: map[string]bool{}, files: map[string]fileCaps{}, uploaders: map[string]FileUploader{}, connects: map[string]Connector{}, notifiers: map[string]Notifier{},
		sockets: map[string]bool{}, issuers: map[string]bool{},
		directs: map[string]DirectOpener{}, finders: map[string]ChannelFinder{}, presences: map[string]PresenceAsker{}, listers: map[string]ChannelLister{},
		editors: map[string]StatusEditor{}, handovers: map[string]Handover{DashboardProvider: DashboardHandover{}},
		chats: map[string]ChatNamer{}, people: map[string]PeopleLister{}, persons: map[string]PersonAsker{}, chatNames: map[string]ChatNameAsker{}, unnamed: map[string]bool{},
		worded: map[string]bool{}, live: map[string]bool{},
	}
	for _, p := range providers {
		name := p.Name()
		if name == "" {
			return Registry{}, fmt.Errorf("gateway: provider %T has an empty name", p)
		}
		if _, dup := reg.providers[name]; dup {
			return Registry{}, fmt.Errorf("gateway: two providers named %q", name)
		}
		if _, ok := p.(Worded); ok {
			reg.worded[name] = true
		}
		if _, ok := p.(Live); ok {
			if err := checkLive(p); err != nil {
				return Registry{}, err
			}
			reg.live[name] = true
		} else if _, ok := p.(Socket); ok {
			// Mounted, a route would be a webhook nothing verifies.
			if len(p.Routes()) > 0 {
				return Registry{}, fmt.Errorf("gateway: provider %q holds a connection and declares routes", name)
			}
			reg.sockets[name] = true
		} else {
			if err := checkRoutes(name, p.Routes()); err != nil {
				return Registry{}, err
			}
			if len(p.Keys()) == 0 {
				return Registry{}, fmt.Errorf("gateway: provider %q declares no secret keys, so it cannot verify anything", name)
			}
		}
		reg.providers[name] = p
		if rp, ok := p.(Replier); ok {
			reg.repliers[name] = rp
		}
		if _, ok := p.(URLReplier); ok {
			reg.toURL[name] = true
		}
		if _, ok := p.(EventReplier); ok {
			reg.events[name] = true
		}
		if _, marked := p.(interface{ RepliesWithFiles() }); marked {
			if _, ok := p.(FileReplier); !ok {
				// Else it would quietly send no files at all.
				return Registry{}, fmt.Errorf("gateway: provider %q replies with files and says no MaxFile", name)
			}
		}
		f, files := p.(FileReplier)
		if _, marked := p.(interface{ ShowsPictures() }); marked && !files {
			// Else its chat would quietly be sent no pictures.
			return Registry{}, fmt.Errorf("gateway: provider %q shows pictures and says no MaxFile", name)
		}
		if files {
			_, whole := p.(WholeFiles)
			_, pictures := p.(PictureReplier)
			if f.MaxFile() <= 0 {
				return Registry{}, fmt.Errorf("gateway: provider %q sends files and takes none: MaxFile is %d", name, f.MaxFile())
			}
			reg.files[name] = fileCaps{most: f.MaxFile(), whole: whole, pictures: pictures}
		}
		if u, ok := p.(FileUploader); ok {
			reg.uploaders[name] = u
		}
		if c, ok := p.(Connector); ok {
			reg.connects[name] = c
		}
		if n, ok := p.(Notifier); ok {
			reg.notifiers[name] = n
		}
		if _, ok := p.(SecretIssuer); ok {
			reg.issuers[name] = true
		}
		if d, ok := p.(DirectOpener); ok {
			reg.directs[name] = d
		}
		if f, ok := p.(ChannelFinder); ok {
			reg.finders[name] = f
		}
		if a, ok := p.(PresenceAsker); ok {
			reg.presences[name] = a
		}
		if l, ok := p.(ChannelLister); ok {
			reg.listers[name] = l
		}
		if e, ok := p.(StatusEditor); ok {
			reg.editors[name] = e
		}
		if h, ok := p.(Handover); ok {
			reg.handovers[name] = h
		}
		if c, ok := p.(ChatNamer); ok {
			reg.chats[name] = c
		}
		if l, ok := p.(PeopleLister); ok {
			reg.people[name] = l
		}
		if a, ok := p.(PersonAsker); ok {
			reg.persons[name] = a
		}
		if a, ok := p.(ChatNameAsker); ok {
			reg.chatNames[name] = a
		}
		if _, ok := p.(AnswersUnnamed); ok {
			reg.unnamed[name] = true
		}
		if s, ok := p.(Setup); ok {
			for _, k := range s.Supplied() {
				if !slices.Contains(p.Keys(), k) {
					return Registry{}, fmt.Errorf("gateway: provider %q is supplied %q, which it does not declare", name, k)
				}
			}
			reg.setups[name] = s
		}
	}
	return reg, nil
}

func (r Registry) Get(name string) (Provider, bool) {
	p, ok := r.providers[name]
	return p, ok
}

// Handover is what a channel of provider name says about hand-overs: the
// provider's own, or the dashboard's for the dashboard, which has no adapter
// and is registered with every registry. A provider that says nothing hands
// over nowhere.
func (r Registry) Handover(name string) (Handover, bool) {
	h, ok := r.handovers[name]
	return h, ok
}

// Replier is how the named provider sends replies, if it sends them at all.
func (r Registry) Replier(name string) (Replier, bool) {
	rp, ok := r.repliers[name]
	return rp, ok
}

// StatusEditor is how the named provider edits a run's status message, if
// it can.
func (r Registry) StatusEditor(name string) (StatusEditor, bool) {
	e, ok := r.editors[name]
	return e, ok
}

// Uploader is how the named provider sends a file in steps, if it does.
func (r Registry) Uploader(name string) (FileUploader, bool) {
	u, ok := r.uploaders[name]
	return u, ok
}

// Connector is how the named provider is pointed at a channel, if it can be.
func (r Registry) Connector(name string) (Connector, bool) {
	c, ok := r.connects[name]
	return c, ok
}

// Notifier is how the named provider tells a waiting sender, if it can.
func (r Registry) Notifier(name string) (Notifier, bool) {
	n, ok := r.notifiers[name]
	return n, ok
}

// DirectOpener is how the named provider opens a direct conversation with a
// person, if it can.
func (r Registry) DirectOpener(name string) (DirectOpener, bool) {
	d, ok := r.directs[name]
	return d, ok
}

// ChannelFinder is how the named provider looks up a channel, if it can.
func (r Registry) ChannelFinder(name string) (ChannelFinder, bool) {
	f, ok := r.finders[name]
	return f, ok
}

// PresenceAsker is how the named provider asks whether a bot is in a
// conversation, if it can.
func (r Registry) PresenceAsker(name string) (PresenceAsker, bool) {
	a, ok := r.presences[name]
	return a, ok
}

// ChannelLister is how the named provider lists its channels, if it can.
func (r Registry) ChannelLister(name string) (ChannelLister, bool) {
	l, ok := r.listers[name]
	return l, ok
}

// ChatOf is the chat people share that a conversation of kind kind is in, or
// "" for none: a direct chat, or a provider whose conversations are in none.
func (r Registry) ChatOf(name string, kind SessionKind, conversation string) string {
	c, ok := r.chats[name]
	if !ok || kind == SessionDirect {
		return ""
	}
	return c.ChatOf(conversation)
}

// PeopleListers is every provider that lists who is in a chat, sorted.
func (r Registry) PeopleListers() []string {
	return slices.Sorted(maps.Keys(r.people))
}

// AnswersUnnamed is whether someone asked in a thread of the named
// provider's answers with their next message there.
func (r Registry) AnswersUnnamed(name string) bool { return r.unnamed[name] }

// TakesReplyURL is whether the named provider's channels say where replies go.
func (r Registry) TakesReplyURL(name string) bool { return r.toURL[name] }

// RepliesWithEvents is whether the named provider sends a run's steps.
func (r Registry) RepliesWithEvents(name string) bool { return r.events[name] }

// SendsFiles is whether the provider sends a file a run hands its person.
func (r Registry) SendsFiles(name string) bool { return r.files[name].most > 0 }

// MaxFile is the most a provider's platform takes in a file, in bytes; 0
// for one that sends none.
func (r Registry) MaxFile(name string) int64 { return r.files[name].most }

// Pictures is whether a provider's chat is sent a chart's picture.
func (r Registry) Pictures(name string) bool { return r.files[name].pictures }

// WholeFiles is whether a provider builds its file message from the bytes.
func (r Registry) WholeFiles(name string) bool { return r.files[name].whole }

// Setup is how the named provider completes its credentials, if it needs to.
func (r Registry) Setup(name string) (Setup, bool) {
	s, ok := r.setups[name]
	return s, ok
}

// IssuesSigningSecret is whether the named provider's platform issues its
// channels' signing secret, which a person then supplies.
func (r Registry) IssuesSigningSecret(name string) bool { return r.issuers[name] }

// HoldsConnection is whether the named provider's channels are a socket's,
// sent by the process that holds it.
func (r Registry) HoldsConnection(name string) bool { return r.sockets[name] }

// CalledByWord is whether the named provider's bots are words in a message.
func (r Registry) CalledByWord(name string) bool { return r.worded[name] }

// ReadLive is whether the named provider's chats are read on their stream.
func (r Registry) ReadLive(name string) bool { return r.live[name] }

// Sockets is every provider that holds a connection, sorted.
func (r Registry) Sockets() []string {
	return slices.Sorted(maps.Keys(r.sockets))
}

// Names is every registered provider, sorted.
func (r Registry) Names() []string {
	return slices.Sorted(maps.Keys(r.providers))
}

// checkLive refuses a provider read on its stream that also has a way in or
// out of its own: a route would be a webhook nothing verifies, a secret or a
// connection one nothing uses, and a reply would tell the answer twice.
func checkLive(p Provider) error {
	_, posts := p.(Replier)
	_, holds := p.(Socket)
	if len(p.Routes()) > 0 || len(p.Keys()) > 0 || posts || holds {
		return fmt.Errorf("gateway: provider %q is read live, so it takes no routes, keys, replies or connection", p.Name())
	}
	return nil
}

func checkRoutes(name string, routes []Route) error {
	if len(routes) == 0 {
		return fmt.Errorf("gateway: provider %q declares no routes", name)
	}

	seen := make(map[Route]bool, len(routes))
	for _, rt := range routes {
		switch {
		case rt.Method == "":
			return fmt.Errorf("gateway: provider %q declares a route with no method", name)
		case rt.Suffix != "" && !strings.HasPrefix(rt.Suffix, "/"):
			return fmt.Errorf("gateway: provider %q has suffix %q, which must start with /", name, rt.Suffix)
		case strings.HasSuffix(rt.Suffix, "/"):
			return fmt.Errorf("gateway: provider %q has suffix %q, which must not end with /", name, rt.Suffix)
		case seen[rt]:
			return fmt.Errorf("gateway: provider %q declares %s %q twice", name, rt.Method, rt.Suffix)
		}
		seen[rt] = true
	}
	return nil
}

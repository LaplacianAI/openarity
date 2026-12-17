package storetest

// Answerer is who answers a message in a conversation.
type Answerer int

const (
	Nobody Answerer = iota
	Builder
	ConversationsAgent
	ChannelsAgent
)

// WhoAnswersCase is one conversation: whether it is the builder's, whether
// it was started with an agent, whether its channel names one (the bot's
// agent the message names, or a custom channel's default), and whether the
// channel is custom, with who answers it.
type WhoAnswersCase struct {
	Name               string
	Builder            bool
	ConversationsAgent bool
	ChannelsAgent      bool
	Custom             bool
	Want               Answerer
}

// WhoAnswers is the one order of who answers, read by the gateway's Go rule
// (TestWhoAnswersIsInOrder) and by CreateChannelRun's pick
// (TestWhoAnswersIsTheSameInTheDatabase), so the two cannot drift: the
// builder in its conversation, the agent the conversation was started with,
// the channel's (its bot's, or a custom channel's default); else nobody,
// never the hub.
var WhoAnswers = []WhoAnswersCase{
	{Name: "the builder", Builder: true, ConversationsAgent: true, ChannelsAgent: true, Want: Builder},
	{Name: "the conversation's agent", ConversationsAgent: true, ChannelsAgent: true, Want: ConversationsAgent},
	{Name: "the conversation's agent, with no bot named", ConversationsAgent: true, Want: ConversationsAgent},
	{Name: "the bot's agent", ChannelsAgent: true, Want: ChannelsAgent},
	{Name: "a custom channel's default", ChannelsAgent: true, Custom: true, Want: ChannelsAgent},
	{Name: "the conversation's agent on a custom channel", ConversationsAgent: true, ChannelsAgent: true, Custom: true, Want: ConversationsAgent},
	{Name: "nobody", Want: Nobody},
}

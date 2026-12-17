package storetest

// Answerer is who answers a message in a conversation.
type Answerer int

const (
	Nobody Answerer = iota
	Builder
	ConversationsAgent
	BotsAgent
)

// WhoAnswersCase is one conversation: whether it is the builder's, whether
// it was started with an agent, and whether the message names a bot (every
// bot names an agent), with who answers it.
type WhoAnswersCase struct {
	Name               string
	Builder            bool
	ConversationsAgent bool
	BotsAgent          bool
	Want               Answerer
}

// WhoAnswers is the one order of who answers, read by the gateway's Go rule
// (TestWhoAnswersIsInOrder) and by CreateChannelRun's pick
// (TestWhoAnswersIsTheSameInTheDatabase), so the two cannot drift: the
// builder in its conversation, the agent the conversation was started with,
// the bot's agent; else nobody, never the hub.
var WhoAnswers = []WhoAnswersCase{
	{"the builder", true, true, true, Builder},
	{"the conversation's agent", false, true, true, ConversationsAgent},
	{"the conversation's agent, with no bot named", false, true, false, ConversationsAgent},
	{"the bot's agent", false, false, true, BotsAgent},
	{"nobody", false, false, false, Nobody},
}

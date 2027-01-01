package channels

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/LaplacianAI/openarity/apps/cli/internal/cli"
	"github.com/LaplacianAI/openarity/apps/cli/internal/client"
	"github.com/LaplacianAI/openarity/apps/cli/internal/output/printer"
)

const maxSecretBytes = 4096

func New(opts *cli.Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "channels",
		Short: "Connect the places a team's messages arrive from",
		Long: "A channel is one provider instance — a Slack workspace, a support tool\n" +
			"posting to a webhook. Its id is the routing key in its own hook URL, and\n" +
			"its signing secret is what proves a request really came from it. The\n" +
			"team's app is one too, with no hook: people link their computers to it.\n\n" +
			"Seeing a team's channels needs only to be in the team. Connecting or\n" +
			"disconnecting one needs channel:write.",
	}

	cmd.AddCommand(
		newListCmd(opts),
		newCreateCmd(opts),
		newUpdateCmd(opts),
		newDeleteCmd(opts),
		newPairCmd(opts),
		newSendersCmd(opts),
		newBotsCmd(opts),
		newDevicesCmd(opts),
	)
	return cmd
}

func newListCmd(opts *cli.Options) *cobra.Command {
	var paging cli.Paging

	cmd := &cobra.Command{
		Use:     "list <team>",
		Aliases: []string{"ls"},
		Short:   "List a team's channels",
		Long: "The team is a name or an id. One page per call; when more remain the\n" +
			"response carries a cursor, which --cursor takes back.\n\n" +
			"No signing secret is shown, here or anywhere else. The brain never\n" +
			"returns one after the moment it was created.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}

			team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
			if err != nil {
				return err
			}

			limit, cursor := paging.Values()
			page, err := cli.Result(api.ListChannelsWithResponse(cmd.Context(), team,
				&client.ListChannelsParams{Limit: limit, Cursor: cursor}))
			if err != nil {
				return err
			}

			return cli.PrintPage(opts, cli.Page[client.ListedChannel]{
				Items:      page.Items,
				NextCursor: page.NextCursor,
				Empty:      "no channels",
				More:       "oa channels list " + args[0],
				Row: func(table *printer.Table, ch client.ListedChannel) {
					table.Row(opts.Styles.Value.Render(ch.Name), ch.Provider,
						opts.Styles.Muted.Render(ch.ID.String()))
				},
			})
		},
	}

	paging.Flags(cmd)
	return cmd
}

func newCreateCmd(opts *cli.Options) *cobra.Command {
	var provider, replyURL, answersIn, triggerWord string
	var noNotify bool
	var agent string
	var secrets credentialFlags

	cmd := &cobra.Command{
		Use:   "create <team> <name>",
		Short: "Connect a channel",
		Long: "Needs channel:write in the team. The name is unique within it, and is\n" +
			"case-insensitive: \"Support\" and \"support\" are the same channel.\n\n" +
			"By default the brain generates the signing secret and prints it once.\n" +
			"That is what you want for a custom integration, where the scheme is\n" +
			"ours and there is nothing to match.\n\n" +
			"When the provider issues its own, such as Meta's App Secret, pass\n" +
			"--secret-stdin and pipe it in:\n\n" +
			"    printf %s \"$APP_SECRET\" | oa channels create platform hooks \\\n" +
			"        --provider custom --agent triage --secret-stdin\n\n" +
			"A provider that needs a credential of its own, such as Telegram's bot\n" +
			"token, takes it with --credential-stdin NAME, which reads that one\n" +
			"value from stdin:\n\n" +
			"    printf %s \"$BOT_TOKEN\" | oa channels create platform bot \\\n" +
			"        --provider telegram --agent triage --credential-stdin bot_token\n\n" +
			"It cannot be combined with --secret-stdin: there is one stdin. A\n" +
			"provider that needs both, as Slack does, takes the signing secret\n" +
			"from a file with --secret-file instead:\n\n" +
			"    printf %s \"$SLACK_BOT_TOKEN\" | oa channels create platform acme \\\n" +
			"        --provider slack --agent triage --credential-stdin bot_token \\\n" +
			"        --secret-file <(printf %s \"$SLACK_SIGNING_SECRET\")\n\n" +
			"There is deliberately no --secret flag. Arguments are readable by\n" +
			"every process on the machine through ps, and they land in shell\n" +
			"history.\n\n" +
			"--agent, required, is the agent that answers the channel, by name or\n" +
			"id: its bot's, or a custom channel's default. Every channel names one;\n" +
			"the team's hub answers no channel.\n\n" +
			"--provider device is the team's app, for people's own computers. A team\n" +
			"has one, with no secret and no hook:\n\n" +
			"    oa channels create platform \"Openarity app\" --provider device \\\n" +
			"        --agent helper\n\n" +
			"--answers-in says where the channel answers: everywhere (the default:\n" +
			"direct chats, and groups where it is mentioned), groups, or direct.\n\n" +
			"--trigger-word is, for the team's app (device), the name people call\n" +
			"its agent by. For WhatsApp it is the word a message must hold to ask\n" +
			"the channel, such as @Fduv: in a group or a direct chat alike, and a\n" +
			"mention of the number no longer does. On your own number you call it\n" +
			"from any chat by typing the word. For a WhatsApp number that is also\n" +
			"your own:\n\n" +
			"    oa channels create platform mine --provider whatsapp --agent triage \\\n" +
			"        --trigger-word @Fduv --no-notify-strangers\n\n" +
			"answers only a message holding the word, and tells nobody waiting\n" +
			"anything.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[1])
			if name == "" {
				return fmt.Errorf("a channel needs a name")
			}
			if strings.TrimSpace(provider) == "" {
				return fmt.Errorf("--provider cannot be empty — it says which adapter parses this channel")
			}
			if strings.TrimSpace(agent) == "" {
				return fmt.Errorf("--agent is required — every channel names the agent that answers it (see oa agents list)")
			}

			body := client.CreateChannelJSONRequestBody{
				Provider: strings.TrimSpace(provider),
				Name:     name,
			}
			if cmd.Flags().Changed("reply-url") {
				u := strings.TrimSpace(replyURL)
				body.ReplyURL = &u
			}
			if cmd.Flags().Changed("answers-in") {
				where, err := answersInFlag(answersIn)
				if err != nil {
					return err
				}
				body.AnswersIn = &where
			}
			if cmd.Flags().Changed("trigger-word") {
				w := strings.TrimSpace(triggerWord)
				body.TriggerWord = &w
			}
			if noNotify {
				off := false
				body.NotifyStrangers = &off
			}
			var err error
			if body.Credentials, body.SigningSecret, err = secrets.read(cmd); err != nil {
				return err
			}

			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}

			team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
			if err != nil {
				return err
			}
			if body.AgentID, err = cli.ResolveAgent(cmd.Context(), api, team, strings.TrimSpace(agent)); err != nil {
				return err
			}

			ch, err := cli.Created(api.CreateChannelWithResponse(cmd.Context(), team, body))
			if err != nil {
				return err
			}

			connection{
				provider: ch.Provider, connected: ch.Connected,
				hookURL: ch.HookURL, secret: ch.SigningSecret, warnings: ch.Warnings,
			}.notes(opts)

			return opts.Out.Print(ch, printer.Options{
				Table: func(table *printer.Table) {
					table.Row(opts.Styles.OK.Render("connected"),
						opts.Styles.Value.Render(ch.Name),
						opts.Styles.Muted.Render(ch.Provider+" "+ch.ID.String()))
					if ch.SigningSecret != nil {
						table.Row(opts.Styles.OK.Render("secret"),
							opts.Styles.Value.Render(*ch.SigningSecret), "")
					}
				},
			})
		},
	}

	cmd.Flags().StringVar(&provider, "provider", "",
		"what the channel is: slack, telegram, whatsapp, custom, or device for the team's app")
	secrets.flags(cmd)
	cmd.Flags().StringVar(&answersIn, "answers-in", "", "where it answers: everywhere, groups or direct")
	cmd.Flags().StringVar(&triggerWord, "trigger-word", "", "the word a message must hold to ask it, such as @Fduv (WhatsApp), or the name people call it by (device)")
	cmd.Flags().StringVar(&agent, "agent", "", "the agent that answers the channel, by name or id (required)")
	cmd.Flags().BoolVar(&noNotify, "no-notify-strangers", false, "tell a sender nobody has let in nothing")
	cmd.Flags().StringVar(&replyURL, "reply-url", "",
		"where the team's replies to this channel's conversations are posted")
	_ = cmd.MarkFlagRequired("provider")

	return cmd
}

func newUpdateCmd(opts *cli.Options) *cobra.Command {
	var name, replyURL, replyMode, answersIn, triggerWord, agent, fastModel string
	var noReplyURL, notify, noNotify bool

	cmd := &cobra.Command{
		Use:   "update <team> <channel>",
		Short: "Rename a channel, or change where its replies go, what they are, or whether it tells strangers they are waiting",
		Long: "Both arguments take a name or an id. Needs channel:write in the team.\n" +
			"Change any of these; what you leave out stays as it is.\n\n" +
			"--name renames the channel: no other channel of the team may have the\n" +
			"name, in any case. Its bots, chats, people and hook URLs stay as they\n" +
			"are. Not the dashboard channel.\n\n" +
			"--reply-url sets where the team's replies are posted; --no-reply-url\n" +
			"stops them, and any reply still waiting is given up rather than sent\n" +
			"later. The URL must be http or https, with no credentials, query or\n" +
			"fragment: every member can read it, and the receiver checks a reply by\n" +
			"its signature instead.\n\n" +
			"--notify-strangers and --no-notify-strangers switch what a sender nobody\n" +
			"has let in is told: that they are waiting, once, and that they are in.\n" +
			"Telegram channels only.\n\n" +
			"--reply-mode final sends a run's answer alone; --reply-mode events sends\n" +
			"each step a person would follow first (\"Using <tool>…\", \"Asking\n" +
			"<agent>…\"), each a message of its own that stays. Not the dashboard\n" +
			"channel, whose stream is every step.\n\n" +
			"--answers-in says where it answers: everywhere (direct chats, and groups\n" +
			"where it is mentioned), groups, or direct. Outside it a message asks\n" +
			"nothing: no answer, and no stranger queued or told.\n\n" +
			"--trigger-word sets the word a message must hold to ask it, such as\n" +
			"@Fduv (WhatsApp), or the name people call it by (device);\n" +
			"--trigger-word \"\" takes it away.\n\n" +
			"--agent gives the channel another agent to answer it, by name or id:\n" +
			"its bot's, or a custom channel's default. Not the dashboard channel,\n" +
			"where each conversation is started with its own.\n\n" +
			"--fast-model names the model that does the quick steps on people's\n" +
			"computers, before the agent is asked, as the model gateway names it.\n" +
			"It is asked one small question first, and one that does not answer is\n" +
			"not saved. The team's app (device) only; --fast-model \"\" takes it away.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			setURL := cmd.Flags().Changed("reply-url")
			if setURL && noReplyURL {
				return fmt.Errorf("pass one of --reply-url or --no-reply-url, not both")
			}
			if notify && noNotify {
				return fmt.Errorf("pass one of --notify-strangers or --no-notify-strangers, not both")
			}
			setMode := cmd.Flags().Changed("reply-mode")
			setWhere := cmd.Flags().Changed("answers-in")
			setWord := cmd.Flags().Changed("trigger-word")
			setAgent := cmd.Flags().Changed("agent")
			setName := cmd.Flags().Changed("name")
			setFast := cmd.Flags().Changed("fast-model")
			if setName && strings.TrimSpace(name) == "" {
				return fmt.Errorf("--name cannot be empty — give the channel's new name")
			}
			if setAgent && strings.TrimSpace(agent) == "" {
				return fmt.Errorf("--agent cannot be empty — name the agent that answers the channel (see oa agents list)")
			}
			if !setName && !setURL && !noReplyURL && !notify && !noNotify && !setMode && !setWhere && !setWord && !setAgent && !setFast {
				return fmt.Errorf("pass --name, --reply-url, --no-reply-url, --notify-strangers, --no-notify-strangers, --reply-mode, --answers-in, --trigger-word, --agent or --fast-model")
			}
			mode := client.UpdateChannelRequestReplyMode(replyMode)
			if setMode && !mode.Valid() {
				return fmt.Errorf("--reply-mode is final or events, not %q", replyMode)
			}
			body := client.UpdateChannelJSONRequestBody{}
			if setName {
				n := strings.TrimSpace(name)
				body.Name = &n
			}
			switch {
			case setURL:
				u := strings.TrimSpace(replyURL)
				if u == "" {
					return fmt.Errorf("--reply-url cannot be empty — use --no-reply-url to stop replies")
				}
				body.ReplyURL = &u
			case noReplyURL:
				none := ""
				body.ReplyURL = &none
			}
			if notify || noNotify {
				body.NotifyStrangers = &notify
			}
			if setMode {
				body.ReplyMode = &mode
			}
			if setWhere {
				where, err := answersInFlag(answersIn)
				if err != nil {
					return err
				}
				body.AnswersIn = &where
			}
			if setWord {
				w := strings.TrimSpace(triggerWord)
				body.TriggerWord = &w
			}
			if setFast {
				m := strings.TrimSpace(fastModel)
				body.FastModel = &m
			}

			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}
			team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
			if err != nil {
				return err
			}
			channel, err := cli.ResolveChannel(cmd.Context(), api, team, args[1])
			if err != nil {
				return err
			}
			if setAgent {
				id, err := cli.ResolveAgent(cmd.Context(), api, team, strings.TrimSpace(agent))
				if err != nil {
					return err
				}
				body.AgentID = &id
			}

			ch, err := cli.Result(api.UpdateChannelWithResponse(cmd.Context(), team, channel, body))
			if err != nil {
				return cli.Needs(err, "channel:write")
			}

			return opts.Out.Print(ch, printer.Options{
				Table: func(table *printer.Table) {
					var what []string
					if body.Name != nil {
						what = append(what, opts.Styles.Muted.Render("renamed"))
					}
					switch {
					case body.ReplyURL != nil && ch.ReplyURL == nil, body.ReplyURL != nil && *ch.ReplyURL == "":
						what = append(what, opts.Styles.Muted.Render("replies stopped"))
					case body.ReplyURL != nil:
						what = append(what, opts.Styles.Muted.Render("replies to ")+cli.Safe(*ch.ReplyURL))
					}
					if body.NotifyStrangers != nil {
						state := "off"
						if ch.NotifyStrangers {
							state = "on"
						}
						what = append(what, opts.Styles.Muted.Render("strangers are told they are waiting: "+state))
					}
					if body.ReplyMode != nil {
						what = append(what, opts.Styles.Muted.Render("replies: "+replyModeWords(string(ch.ReplyMode))))
					}
					if body.AnswersIn != nil {
						what = append(what, opts.Styles.Muted.Render("answers "+answersInWords(ch.AnswersIn)))
					}
					if body.TriggerWord != nil {
						what = append(what, opts.Styles.Muted.Render(triggerWords(ch.TriggerWord)))
					}
					if body.FastModel != nil {
						fast := opts.Styles.Muted.Render("no fast model")
						if ch.FastModel != "" {
							fast = opts.Styles.Muted.Render("fast model ") + cli.Safe(ch.FastModel)
						}
						what = append(what, fast)
					}
					if body.AgentID != nil {
						// Who answers now, by the agent's own name, read back
						// only for this table: its id when that fails.
						answerer := body.AgentID.String()
						if a, err := cli.Result(api.GetAgentWithResponse(cmd.Context(), team, *body.AgentID)); err == nil {
							answerer = a.Name
						}
						what = append(what, opts.Styles.Muted.Render("answered by ")+cli.Safe(answerer))
					}
					table.Row(opts.Styles.OK.Render("updated"), opts.Styles.Value.Render(ch.Name),
						strings.Join(what, opts.Styles.Muted.Render("; ")))
				},
			})
		},
	}

	cmd.Flags().StringVar(&name, "name", "", "a new name for the channel, unique in the team")
	cmd.Flags().StringVar(&fastModel, "fast-model", "", "the model that does the quick steps on people's computers; \"\" for none")
	cmd.Flags().StringVar(&replyURL, "reply-url", "", "where the team's replies are posted")
	cmd.Flags().BoolVar(&noReplyURL, "no-reply-url", false, "stop sending replies")
	cmd.Flags().BoolVar(&notify, "notify-strangers", false, "tell a sender nobody has let in that they are waiting, and that they are in")
	cmd.Flags().BoolVar(&noNotify, "no-notify-strangers", false, "stop telling them")
	cmd.Flags().StringVar(&answersIn, "answers-in", "", "where it answers: everywhere, groups or direct")
	cmd.Flags().StringVar(&triggerWord, "trigger-word", "", `the word a message must hold to ask it, such as @Fduv, or the name people call it by; "" takes it away (WhatsApp, device)`)
	cmd.Flags().StringVar(&replyMode, "reply-mode", "", "final: the answer alone; events: each step, then the answer")
	cmd.Flags().StringVar(&agent, "agent", "", "another agent to answer the channel, by name or id")
	return cmd
}

// triggerWords says how the channel is called now.
func triggerWords(word string) string {
	if word == "" {
		return "called as before: direct chats, and groups where it is mentioned"
	}
	return "called by " + cli.Safe(word)
}

// answersInFlag is --answers-in as the brain takes it.
func answersInFlag(v string) (client.AnswersIn, error) {
	where := client.AnswersIn(strings.TrimSpace(v))
	if !where.Valid() {
		return "", fmt.Errorf("--answers-in is everywhere, groups or direct, not %q", v)
	}
	return where, nil
}

func answersInWords(where client.AnswersIn) string {
	switch where {
	case client.AnswersInGroups:
		return "only in groups, where it is mentioned"
	case client.AnswersInDirect:
		return "only in direct chats"
	case client.AnswersInEverywhere:
		return "in direct chats, and groups where it is mentioned"
	default:
		return "in direct chats, and groups where it is mentioned"
	}
}

func replyModeWords(mode string) string {
	if mode == string(client.ChannelReplyModeEvents) {
		return "every step, then the answer"
	}
	return "the answer alone"
}

// telegramHint is the one step Telegram leaves to the person: pointing the bot
// at the channel. The token stays a placeholder; this process never echoes it.
func telegramHint(hookURL, secret string) string {
	return "Point the bot at the brain, replacing what is in <>:\n\n" +
		"  curl https://api.telegram.org/bot<bot token>/setWebhook \\\n" +
		"    -d url=" + hookURL + " \\\n" +
		"    -d secret_token=" + secret + " \\\n" +
		"    -d 'allowed_updates=[\"message\"]'"
}

// slackHint is the one step Slack leaves to the person: saving the Request
// URL in the app's settings, which Slack checks at once.
func slackHint(hookURL string) string {
	return "One step left in Slack: in the app's Event Subscriptions, turn events on and\n" +
		"set the Request URL to\n\n  " + hookURL + "\n\n" +
		"Slack checks it straight away and shows Verified. Then Save Changes."
}

// connection is what the brain says of an account it has just been given:
// a channel created, a bot added, or a bot's new token.
type connection struct {
	provider  string
	bot       bool // a bot's account, else a channel's
	word      bool // whether the bot is asked by a word of its own
	connected bool
	hookURL   *string
	secret    *string
	warnings  *[]string
}

// notes says what the person still has to do, and what the brain says of
// the account. A note prints in a table only, on stdout before it: in json
// or yaml it is dropped and the document stays one, the hook URL, the
// secret and the warnings being fields of it.
func (c connection) notes(opts *cli.Options) {
	if c.secret != nil {
		opts.Out.Note(opts.Styles.Muted.Render("the signing secret is shown once and cannot be read back"))
	}
	switch {
	case c.provider == "device":
		// No platform sends anything: the brain has it as connected from the
		// moment it is made.
		switch {
		case !c.bot:
			opts.Out.Note("People link their own computers to it from the app.")
		case c.word:
			opts.Out.Note("People call it by its word, among the first three they say.")
		default:
			opts.Out.Note("People call it by its agent's name, and it hears what is for nobody else.")
		}
	case c.connected:
		platform := cli.Safe(c.provider)
		if platform == "" {
			platform = "the platform" // a brain from before bots said which
		}
		whose := "this channel's"
		if c.bot {
			whose = "this bot's"
		}
		opts.Out.Note(platform + " now sends " + whose + " messages to the brain.")
	case c.provider == "telegram" && c.hookURL != nil && c.secret != nil:
		// The brain had no public https address to point the bot at.
		opts.Out.Note(telegramHint(*c.hookURL, *c.secret))
	case c.provider == "telegram" && c.hookURL != nil:
		// A new token for a bot that keeps its secret, which cannot be read
		// back: the one shown when the bot was added.
		opts.Out.Note(telegramHint(*c.hookURL, "<its signing secret>"))
	case c.provider == "slack" && c.hookURL != nil:
		// Slack has no API to set it: the person pastes it.
		opts.Out.Note(slackHint(*c.hookURL))
	}
	// The brain's sentence about how the provider's account is set up, such
	// as a Telegram bot whose privacy mode hides group messages.
	if c.warnings != nil {
		for _, w := range *c.warnings {
			opts.Out.Note(opts.Styles.Warn.Render("warning") + " " + cli.Line(w))
		}
	}
}

// credentialFlags are how a channel's or a bot's credential and signing
// secret come in: from stdin or a file, never as an argument, which every
// process can read through ps and which lands in shell history.
type credentialFlags struct {
	credentialStdin, secretFile string
	secretStdin                 bool
	// forBot, set where the flags are declared, is a bot's: its secret
	// comes only with its credentials, which take stdin, so it has no
	// --secret-stdin. A channel's secret may come alone, as a custom
	// channel's does.
	forBot bool
}

func (f *credentialFlags) flags(cmd *cobra.Command) {
	if f.forBot {
		cmd.Flags().StringVar(&f.secretFile, "secret-file", "",
			"read the Slack app's signing secret from this file, with --credential-stdin; a Telegram bot's is generated")
	} else {
		cmd.Flags().BoolVar(&f.secretStdin, "secret-stdin", false,
			"read the provider's own signing secret from stdin instead of generating one")
		cmd.Flags().StringVar(&f.secretFile, "secret-file", "",
			"read the provider's own signing secret from this file, for a provider that also needs --credential-stdin")
	}
	cmd.Flags().StringVar(&f.credentialStdin, "credential-stdin", "",
		"read the value of the named credential, such as bot_token, from stdin")
}

// read is the credential and the signing secret the flags name, nil for
// each not asked for. There is one stdin, so only one flag may read it; a
// refusal comes before anything is read.
func (f *credentialFlags) read(cmd *cobra.Command) (*map[string]string, *string, error) {
	fromStdin := cmd.Flags().Changed("credential-stdin")
	fromFile := cmd.Flags().Changed("secret-file")
	switch {
	case f.secretStdin && fromStdin:
		return nil, nil, fmt.Errorf("--secret-stdin and --credential-stdin both read stdin — pass only one")
	case f.secretStdin && fromFile:
		return nil, nil, fmt.Errorf("--secret-stdin and --secret-file both give the signing secret — pass only one")
	case fromFile && strings.TrimSpace(f.secretFile) == "":
		return nil, nil, fmt.Errorf("--secret-file needs the path of the file that holds the signing secret")
	case f.forBot && fromFile && !fromStdin:
		return nil, nil, fmt.Errorf("a bot's signing secret goes with its credentials — add --credential-stdin, such as bot_token")
	}
	var creds *map[string]string
	if fromStdin {
		name := strings.TrimSpace(f.credentialStdin)
		if name == "" {
			return nil, nil, fmt.Errorf("--credential-stdin needs the credential's name, for example bot_token")
		}
		value, err := readStdin(cmd.InOrStdin(), "the "+name+" credential", "pipe it in, or drop --credential-stdin")
		if err != nil {
			return nil, nil, err
		}
		creds = &map[string]string{name: value}
	}
	var secret string
	var err error
	switch {
	case f.secretStdin:
		secret, err = readSecret(cmd.InOrStdin())
	case fromFile:
		secret, err = readSecretFile(f.secretFile)
	default:
		return creds, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return creds, &secret, nil
}

func readSecret(in io.Reader) (string, error) {
	return readStdin(in, "the signing secret", "pipe the secret in, or drop --secret-stdin to have one generated")
}

// readSecretFile reads the signing secret from a file, or from a process
// substitution, which is how it stays out of ps and shell history.
func readSecretFile(path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // G304: the person names the file their secret is in
	if err != nil {
		return "", fmt.Errorf("open the signing secret file: %w", err)
	}
	defer func() { _ = f.Close() }()
	return readFrom(f, "the signing secret", "the file is empty", "in "+path)
}

func readStdin(in io.Reader, what, advice string) (string, error) {
	return readFrom(in, what, "nothing arrived on stdin — "+advice, "on stdin")
}

func readFrom(in io.Reader, what, empty, where string) (string, error) {
	raw, err := io.ReadAll(io.LimitReader(in, maxSecretBytes+1))
	if err != nil {
		return "", fmt.Errorf("read %s %s: %w", what, where, err)
	}
	if len(raw) > maxSecretBytes {
		return "", fmt.Errorf("%s %s is over %d bytes — is that the right pipe?", what, where, maxSecretBytes)
	}

	value := strings.TrimRight(string(raw), "\r\n")
	if strings.TrimSpace(value) == "" {
		return "", errors.New(empty)
	}
	return value, nil
}

func newDeleteCmd(opts *cli.Options) *cobra.Command {
	return &cobra.Command{
		Use:     "delete <team> <channel>",
		Aliases: []string{"rm"},
		Short:   "Disconnect a channel",
		Long: "Both arguments take a name or an id. Needs channel:write in the team.\n\n" +
			"The signing secret is deleted with the channel, so anything still\n" +
			"posting to its hook URL stops being able to. Reconnecting means a new\n" +
			"channel with a new id, and every sender approved on the old one is\n" +
			"gone with it.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}

			team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
			if err != nil {
				return err
			}
			channel, err := cli.ResolveChannel(cmd.Context(), api, team, args[1])
			if err != nil {
				return err
			}

			if err := cli.NoContent(
				api.DeleteChannelWithResponse(cmd.Context(), team, channel)); err != nil {
				return err
			}

			return opts.Out.Print(
				client.Channel{ID: channel, TeamID: team, Name: args[1]},
				printer.Options{
					Table: func(table *printer.Table) {
						table.Row(opts.Styles.OK.Render("disconnected"),
							opts.Styles.Value.Render(args[1]),
							opts.Styles.Muted.Render(channel.String()))
					},
				})
		},
	}
}

// Package memory is oa memory: what a team's agents remember about the team,
// one agent's work, a group conversation, someone in a chat, and, with --mine,
// about you.
package memory

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"
	"github.com/spf13/cobra"

	"github.com/LaplacianAI/openarity/apps/cli/internal/cli"
	"github.com/LaplacianAI/openarity/apps/cli/internal/client"
	"github.com/LaplacianAI/openarity/apps/cli/internal/output/printer"
)

const (
	readPermission  = "memory:read"
	writePermission = "memory:write"
	// byID are what a command on a memory named by its id may need: it does
	// not know whose memory it is until the brain answers.
	readByID  = readPermission + " (session:read_all for a conversation's, or one about someone)"
	writeByID = writePermission + " (agent:write as well for an agent's, session:read_all for a conversation's or one about someone)"
	// shownChars is how much of a memory a list shows before cutting it.
	shownChars = 72
)

func New(opts *cli.Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "memory",
		Short: "What a team's agents remember, and what waits for your yes",
		Long: "A memory is one short fact. With no owner flag it is the team's;\n" +
			"--agent makes it one agent's, --conversation a group conversation's,\n" +
			"and --mine yours, which nobody else reads. --about is what is known of\n" +
			"someone in a chat, which agents use in that chat alone. One marked\n" +
			"--always goes in the prompt of every run it reaches.\n\n" +
			"The team's needs memory:write, an agent's agent:write as well, and a\n" +
			"conversation's, or one about someone, session:read_all, to read it too.",
	}
	cmd.AddCommand(
		newListCmd(opts),
		newAddCmd(opts),
		newGetCmd(opts),
		newEditCmd(opts),
		newRemoveCmd(opts),
		newRestoreCmd(opts),
		newHistoryCmd(opts),
		newForgetCmd(opts),
		newWaitingCmd(opts),
		newKeepCmd(opts),
		newDeclineCmd(opts),
		newLearningCmd(opts),
	)
	return cmd
}

// owner is whose memory a command means, from its flags.
type owner struct {
	agent        string
	conversation string
	about        string
	mine         bool
	// aboutMe is what is known of the caller in chats: listed alone, as they
	// may delete a line of it (rm --mine) and nothing else.
	aboutMe bool
}

func (o *owner) bind(cmd *cobra.Command) {
	cmd.Flags().StringVar(&o.agent, "agent", "", "an agent's memory, by name or id")
	cmd.Flags().StringVar(&o.conversation, "conversation", "", "a group conversation's memory, by id")
	cmd.Flags().StringVar(&o.about, "about", "", "what is known of someone in the team's chats, by name or id")
	cmd.Flags().BoolVar(&o.mine, "mine", false, "your own memory")
	cmd.MarkFlagsMutuallyExclusive("agent", "conversation", "about", "mine")
}

// names refuses an --about that names no one, which would read as the team's.
func (o *owner) names(cmd *cobra.Command) error {
	if cmd.Flags().Changed("about") && strings.TrimSpace(o.about) == "" {
		return errNoOne
	}
	return nil
}

// resolved is an owner as the API names it.
type resolved struct {
	scope   client.AddMemoryRequestScope
	agent   *uuid.UUID
	session *uuid.UUID
	// who is whom it is about, for what is known of someone.
	who someone
}

func (o owner) resolve(ctx context.Context, api *client.ClientWithResponses, team uuid.UUID) (resolved, error) {
	switch {
	case o.agent != "":
		id, err := cli.ResolveAgent(ctx, api, team, o.agent)
		if err != nil {
			return resolved{}, err
		}
		return resolved{scope: client.AddMemoryRequestScopeAgent, agent: &id}, nil
	case o.conversation != "":
		id, err := uuid.Parse(o.conversation)
		if err != nil {
			return resolved{}, fmt.Errorf("--conversation takes the conversation's id; %q is not one", o.conversation)
		}
		return resolved{scope: client.AddMemoryRequestScopeConversation, session: &id}, nil
	case o.about != "":
		r := resolved{scope: client.AddMemoryRequestScopeAbout}
		var err error
		r.who, err = whoIs(ctx, api, team, o.about)
		return r, err
	default:
		return resolved{scope: client.AddMemoryRequestScopeTeam}, nil
	}
}

// needs is the permission a refused command on this owner's memory lacked.
func (r resolved) needs(write bool) string {
	switch r.scope {
	case client.AddMemoryRequestScopeAgent:
		if write {
			return writePermission + " and agent:write"
		}
	case client.AddMemoryRequestScopeConversation, client.AddMemoryRequestScopeAbout:
		if write {
			return writePermission + " and session:read_all"
		}
		return readPermission + " and session:read_all"
	case client.AddMemoryRequestScopeTeam:
	}
	if write {
		return writePermission
	}
	return readPermission
}

// one is the team and the memory a command names.
func one(ctx context.Context, opts *cli.Options, args []string) (*client.ClientWithResponses, uuid.UUID, uuid.UUID, error) {
	id, err := uuid.Parse(args[1])
	if err != nil {
		return nil, uuid.Nil, uuid.Nil, fmt.Errorf("a memory is named by its id; %q is not one (`oa memory list` shows them)", args[1])
	}
	api, err := opts.API(ctx)
	if err != nil {
		return nil, uuid.Nil, uuid.Nil, err
	}
	team, err := cli.ResolveTeam(ctx, api, args[0])
	if err != nil {
		return nil, uuid.Nil, uuid.Nil, err
	}
	return api, team, id, nil
}

// until reads a --until date, refusing one that is not a date before
// anything is sent.
func until(s string) (*openapi_types.Date, error) {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return nil, fmt.Errorf("--until takes a date as YYYY-MM-DD, not %q", s)
	}
	return &openapi_types.Date{Time: t}, nil
}

func newListCmd(opts *cli.Options) *cobra.Command {
	var (
		o       owner
		paging  cli.Paging
		dropped bool
		query   string
	)
	cmd := &cobra.Command{
		Use:     "list <team>",
		Aliases: []string{"ls"},
		Short:   "List the team's memories, an agent's, a conversation's, those about someone or yours",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := o.names(cmd); err != nil {
				return err
			}
			if dropped && o.mine {
				return errors.New("--dropped has nothing to show with --mine: your own memory is deleted, never kept")
			}
			if dropped && o.aboutMe {
				return errors.New("--dropped is not shown with --about-me: those lines are kept for who may restore them")
			}
			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}
			team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
			if err != nil {
				return err
			}
			limit, cursor := paging.Values()
			var q *string
			if query != "" {
				q = &query
			}
			var page *client.MemoryPage
			var r resolved
			if o.mine || o.aboutMe {
				scope := client.ListMyMemoriesParamsScopeUser
				if o.aboutMe {
					scope = client.ListMyMemoriesParamsScopeAbout
				}
				page, err = cli.Result(api.ListMyMemoriesWithResponse(cmd.Context(), team,
					&client.ListMyMemoriesParams{Limit: limit, Cursor: cursor, Q: q, Scope: &scope}))
			} else {
				if r, err = o.resolve(cmd.Context(), api, team); err != nil {
					return err
				}
				statuses := []client.MemoryStatus{client.MemoryStatusActive}
				if dropped {
					statuses = append(statuses, client.MemoryStatusDropped, client.MemoryStatusReplaced)
				}
				scope := client.ListMemoriesParamsScope(r.scope)
				var about *uuid.UUID
				if r.who != nil {
					about = &r.who[0].PersonID
				}
				page, err = cli.Result(api.ListMemoriesWithResponse(cmd.Context(), team, &client.ListMemoriesParams{
					Limit: limit, Cursor: cursor, Q: q, Scope: &scope, Agent: r.agent, Session: r.session, About: about, Status: &statuses,
				}))
			}
			if err != nil {
				return cli.Needs(err, r.needs(false))
			}
			return cli.PrintPage(opts, cli.Page[client.Memory]{
				Items:      page.Items,
				NextCursor: page.NextCursor,
				Empty:      "no memories",
				More:       "oa memory list " + cli.ShellWord(args[0]) + o.flags() + listFlags(dropped, query, limit),
				Row: func(table *printer.Table, m client.Memory) {
					if r.who != nil || o.aboutMe {
						aboutRow(table, opts, m)
						return
					}
					row(table, opts, m)
				},
			})
		},
	}
	o.bind(cmd)
	cmd.Flags().Lookup("mine").Usage = "your own memory; each is cut to a line, and -o json shows it whole"
	cmd.Flags().BoolVar(&o.aboutMe, "about-me", false, "what agents know of you in the team's chats, which takes no permission; delete a line with `rm --mine`")
	cmd.MarkFlagsMutuallyExclusive("agent", "conversation", "about", "mine", "about-me")
	paging.Flags(cmd)
	cmd.Flags().BoolVar(&dropped, "dropped", false, "the dropped and replaced ones too")
	cmd.Flags().StringVar(&query, "query", "", "only those whose text holds this, ignoring case")
	return cmd
}

// flags are the owner flags again, for the next page's command.
func (o owner) flags() string {
	switch {
	case o.agent != "":
		return " --agent " + cli.ShellWord(o.agent)
	case o.conversation != "":
		return " --conversation " + cli.ShellWord(o.conversation)
	case o.about != "":
		return " --about " + cli.ShellWord(o.about)
	case o.mine:
		return " --mine"
	case o.aboutMe:
		return " --about-me"
	default:
		return ""
	}
}

func listFlags(dropped bool, query string, limit *int32) string {
	s := ""
	if dropped {
		s += " --dropped"
	}
	if query != "" {
		s += " --query " + cli.ShellWord(query)
	}
	if limit != nil {
		s += fmt.Sprintf(" --limit %d", *limit)
	}
	return s
}

// alwaysWord refuses --always followed by a word of its own: a bool flag
// takes its value only with =, so "--always false" would keep "false" in the
// text and the memory always, and an edit of your own deletes the old text.
func alwaysWord(cmd *cobra.Command, text []string) error {
	if !cmd.Flags().Changed("always") {
		return nil
	}
	for _, w := range text {
		if v, err := strconv.ParseBool(strings.TrimSpace(w)); err == nil {
			return fmt.Errorf("%q beside --always reads as its value, which takes =: write --always=%t, "+
				"or quote the text if %q belongs in it", w, v, w)
		}
	}
	return nil
}

// ownWrite is what a write by id may need: only memory:write for your own.
func ownWrite(mine bool) string {
	if mine {
		return writePermission
	}
	return writeByID
}

// mineHint adds to a memory not found where else it may be: your own are
// reached only with --mine, and the team's only without it.
func mineHint(err error, mine, takesMine bool) error {
	if err == nil || !strings.Contains(err.Error(), "memory not found") {
		return err
	}
	switch {
	case mine:
		return fmt.Errorf("%w; --mine reaches only your own memory, and what is known of you (`oa memory list <team> --about-me`)", err)
	case takesMine:
		return fmt.Errorf("%w; your own memory is reached with --mine", err)
	default:
		return fmt.Errorf("%w; your own memory is not read here: `oa memory list <team> --mine -o json` shows it whole", err)
	}
}

// row is one memory in a list: its id, whether it is always in the prompt,
// its text cut to a line, and what holds it back.
func row(table *printer.Table, opts *cli.Options, m client.Memory) {
	always := ""
	if m.Always {
		always = opts.Styles.Value.Render("always")
	}
	table.Row(opts.Styles.Muted.Render(m.ID.String()), always, cut(cli.Line(m.Text)), state(opts, m),
		opts.Styles.Muted.Render(m.ChangedAt.UTC().Format(time.DateOnly)))
}

// state is what a list says of a memory beside its text: not active, ended,
// or the day it holds until.
func state(opts *cli.Options, m client.Memory) string {
	switch {
	case m.Status != client.MemoryStatusActive:
		return opts.Styles.Muted.Render(string(m.Status))
	case m.Ended:
		return opts.Styles.Muted.Render("ended")
	case m.ValidUntil != nil:
		return "until " + m.ValidUntil.Format(time.DateOnly)
	default:
		return ""
	}
}

func cut(s string) string {
	if utf8.RuneCountInString(s) <= shownChars {
		return s
	}
	return string([]rune(s)[:shownChars-1]) + "…"
}

func newAddCmd(opts *cli.Options) *cobra.Command {
	var (
		o      owner
		chat   string
		always bool
		date   string
	)
	cmd := &cobra.Command{
		Use:   "add <team> <text>",
		Short: "Keep a memory: the team's, an agent's, a conversation's, about someone or yours",
		Example: "  oa memory add acme \"Prod runs on GCP.\" --always\n" +
			"  oa memory add acme --agent deployer \"The deploy repo is infra-live.\"\n" +
			"  oa memory add acme --about Raj --chat \"#finance\" \"approves payouts over 5,000 €\"\n" +
			"  oa memory add acme --mine \"I work in IST.\" --always --until 2026-12-31",
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := o.names(cmd); err != nil {
				return err
			}
			switch {
			case cmd.Flags().Changed("chat") && o.about == "":
				return errors.New("--chat says where a line about someone is used, so it goes with --about")
			case cmd.Flags().Changed("chat") && strings.TrimSpace(chat) == "":
				return errors.New("--chat names one of the chats they are in, by name or id")
			case always && o.about != "":
				return errors.New("what is known of someone is beside their name in the list of who is in the chat, so it takes no --always")
			}
			if err := alwaysWord(cmd, args[1:]); err != nil {
				return err
			}
			text := strings.TrimSpace(strings.Join(args[1:], " "))
			if text == "" {
				return errors.New("a memory needs some text")
			}
			var valid *openapi_types.Date
			if cmd.Flags().Changed("until") {
				var err error
				if valid, err = until(date); err != nil {
					return err
				}
			}
			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}
			team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
			if err != nil {
				return err
			}
			var m *client.Memory
			r := resolved{scope: client.AddMemoryRequestScopeTeam}
			whose := ""
			if o.mine {
				m, err = cli.Created(api.AddMyMemoryWithResponse(cmd.Context(), team,
					client.MyMemoryRequest{Text: text, Always: &always, ValidUntil: valid}))
			} else {
				if r, err = o.resolve(cmd.Context(), api, team); err != nil {
					return err
				}
				var person *uuid.UUID
				if r.who != nil {
					there, err := r.who.in(chat)
					if err != nil {
						return err
					}
					person = &there.PersonID
					whose = cli.Line(r.who[0].Name) + ", for " + chatName(there) + " alone; agents do not change it"
				}
				m, err = cli.Created(api.AddMemoryWithResponse(cmd.Context(), team, client.AddMemoryRequest{
					Scope: r.scope, AgentID: r.agent, SessionID: r.session, PersonID: person, Text: text, Always: &always, ValidUntil: valid,
				}))
			}
			if err != nil {
				return cli.Needs(err, r.needs(true))
			}
			return printMemoryOf(opts, m, "kept", whose)
		},
	}
	o.bind(cmd)
	cmd.Flags().StringVar(&chat, "chat", "", "with --about, the chat it is used in, by name or id; needed for someone in several")
	cmd.Flags().BoolVar(&always, "always", false, "put it in the prompt of every run it reaches")
	cmd.Flags().StringVar(&date, "until", "", "the last day it holds, YYYY-MM-DD; after it, it is in no prompt")
	return cmd
}

func newGetCmd(opts *cli.Options) *cobra.Command {
	return &cobra.Command{
		Use:   "get <team> <memory>",
		Short: "Show one memory",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, team, id, err := one(cmd.Context(), opts, args)
			if err != nil {
				return err
			}
			m, err := cli.Result(api.GetMemoryWithResponse(cmd.Context(), team, id))
			if err != nil {
				return mineHint(cli.Needs(err, readByID), false, false)
			}
			return printMemory(opts, m, "")
		},
	}
}

func newEditCmd(opts *cli.Options) *cobra.Command {
	var (
		always  bool
		date    string
		noUntil bool
		mine    bool
	)
	cmd := &cobra.Command{
		Use:   "edit <team> <memory> [text]",
		Short: "Change a memory; what is not given stays",
		Long: "An edit is a new memory that replaces the old one, which is kept and can\n" +
			"be restored. Your own (--mine) is replaced and the old text deleted.",
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			// What the flags say is read before anything is asked of the brain.
			if err := alwaysWord(cmd, args[2:]); err != nil {
				return err
			}
			body := map[string]any{}
			if len(args) > 2 {
				text := strings.TrimSpace(strings.Join(args[2:], " "))
				if text == "" {
					return errors.New("the new text is empty")
				}
				body["text"] = text
			}
			if cmd.Flags().Changed("always") {
				body["always"] = always
			}
			switch {
			case cmd.Flags().Changed("until") && noUntil:
				return errors.New("--until and --no-until contradict each other")
			case cmd.Flags().Changed("until"):
				d, err := until(date)
				if err != nil {
					return err
				}
				body["valid_until"] = d
			case noUntil:
				// Null clears the date; left out keeps it, which the
				// generated request cannot tell apart.
				body["valid_until"] = nil
			}
			if len(body) == 0 {
				return errors.New("say what to change: new text, --always=true|false, --until or --no-until")
			}
			raw, err := json.Marshal(body)
			if err != nil {
				return err
			}
			api, team, id, err := one(cmd.Context(), opts, args)
			if err != nil {
				return err
			}
			var m *client.Memory
			if mine {
				m, err = cli.Result(api.EditMyMemoryWithBodyWithResponse(cmd.Context(), team, id,
					"application/json", bytes.NewReader(raw)))
			} else {
				m, err = cli.Result(api.EditMemoryWithBodyWithResponse(cmd.Context(), team, id,
					"application/json", bytes.NewReader(raw)))
			}
			if err != nil {
				return mineHint(cli.Needs(err, ownWrite(mine)), mine, true)
			}
			return printMemory(opts, m, "edited")
		},
	}
	cmd.Flags().BoolVar(&always, "always", false, "whether it goes in the prompt of every run it reaches: --always=true or --always=false")
	cmd.Flags().StringVar(&date, "until", "", "a new last day, YYYY-MM-DD")
	cmd.Flags().BoolVar(&noUntil, "no-until", false, "hold it with no end")
	cmd.Flags().BoolVar(&mine, "mine", false, "it is your own memory")
	return cmd
}

func newRemoveCmd(opts *cli.Options) *cobra.Command {
	var mine bool
	cmd := &cobra.Command{
		Use:     "rm <team> <memory>",
		Aliases: []string{"drop"},
		Short:   "Drop a memory, kept so it can be restored; with --mine, delete yours",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, team, id, err := one(cmd.Context(), opts, args)
			if err != nil {
				return err
			}
			did := "dropped"
			if mine {
				// Whoever is in the team may, so there is no permission to name.
				did = "deleted"
				err = cli.NoContent(api.DeleteMyMemoryWithResponse(cmd.Context(), team, id))
			} else {
				err = cli.Needs(cli.NoContent(api.DropMemoryWithResponse(cmd.Context(), team, id)), writeByID)
			}
			if err != nil {
				return mineHint(err, mine, true)
			}
			return opts.Out.Print(map[string]string{"id": id.String(), "status": did}, printer.Options{
				Table: func(table *printer.Table) {
					table.Row(opts.Styles.OK.Render(did), opts.Styles.Muted.Render(id.String()))
				},
			})
		},
	}
	cmd.Flags().BoolVar(&mine, "mine", false, "it is your own memory, or a line known of you in a chat, and is deleted for good")
	return cmd
}

func newRestoreCmd(opts *cli.Options) *cobra.Command {
	return &cobra.Command{
		Use:   "restore <team> <memory>",
		Short: "Make a dropped or replaced memory active again",
		Long:  "The memory that replaced it, if active, is replaced by it in turn.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, team, id, err := one(cmd.Context(), opts, args)
			if err != nil {
				return err
			}
			m, err := cli.Result(api.RestoreMemoryWithResponse(cmd.Context(), team, id))
			if err != nil {
				return mineHint(cli.Needs(err, writeByID), false, false)
			}
			return printMemory(opts, m, "restored")
		},
	}
}

func newHistoryCmd(opts *cli.Options) *cobra.Command {
	return &cobra.Command{
		Use:   "history <team> <memory>",
		Short: "List every version of a memory, newest first",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, team, id, err := one(cmd.Context(), opts, args)
			if err != nil {
				return err
			}
			got, err := cli.Result(api.GetMemoryHistoryWithResponse(cmd.Context(), team, id))
			if err != nil {
				return mineHint(cli.Needs(err, readByID), false, false)
			}
			versions := make([]client.Memory, 0, len(*got))
			versions = append(versions, *got...)
			return opts.Out.Print(versions, printer.Options{
				Table: func(table *printer.Table) {
					for _, m := range versions {
						row(table, opts, m)
					}
				},
			})
		},
	}
}

func newForgetCmd(opts *cli.Options) *cobra.Command {
	var mine, yes bool
	cmd := &cobra.Command{
		Use:   "forget <team> --mine",
		Short: "Delete every memory of yours in a team, for good",
		Long: "What agents know of you in the team's chats is not among them:\n" +
			"`oa memory list <team> --about-me` lists it, and `oa memory rm --mine`\n" +
			"deletes a line of it. What was found in your private chats, and not shared,\n" +
			"goes with them.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !mine {
				return errors.New("forget deletes only your own memory; say so with --mine")
			}
			if opts.NonInteractive && !yes {
				return errors.New("forget asks for the team's name to be typed — pass --yes to skip that")
			}
			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}
			team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
			if err != nil {
				return err
			}
			if !yes {
				if err := confirm(cmd, opts, args[0]); err != nil {
					return err
				}
			}
			got, err := cli.Result(api.ForgetMyMemoriesWithResponse(cmd.Context(), team))
			if err != nil {
				// Any member may forget their own; there is no permission to name.
				return err
			}
			return opts.Out.Print(got, printer.Options{
				Table: func(table *printer.Table) {
					noun := "memories"
					if got.Deleted == 1 {
						noun = "memory"
					}
					table.Row(opts.Styles.OK.Render("forgotten"), fmt.Sprintf("%d %s deleted", got.Deleted, noun))
				},
			})
		},
	}
	cmd.Flags().BoolVar(&mine, "mine", false, "your own memory, the only kind forget deletes")
	cmd.Flags().BoolVar(&yes, "yes", false, "delete without asking for the team's name")
	return cmd
}

// confirm asks on stderr, so the prompt is seen under -o json too, and takes
// only the team's name as it was typed: a y is too easy to type by habit.
func confirm(cmd *cobra.Command, opts *cli.Options, team string) error {
	fmt.Fprintf(opts.Stderr,
		"Delete every memory of yours in %q? This cannot be undone. What agents know of you in its chats stays. Type the team's name to confirm: ", team)
	line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	if err != nil && line == "" {
		return errors.New("no name was typed, so nothing was deleted")
	}
	if strings.TrimRight(line, "\r\n") != team {
		return errors.New("that is not the team's name, so nothing was deleted")
	}
	return nil
}

func printMemory(opts *cli.Options, m *client.Memory, did string) error {
	return printMemoryOf(opts, m, did, "")
}

// printMemoryOf is printMemory with whose it is in words, where that is known;
// "" says it by id.
func printMemoryOf(opts *cli.Options, m *client.Memory, did, by string) error {
	return opts.Out.Print(m, printer.Options{
		Table: func(table *printer.Table) {
			label := opts.Styles.Label.Render
			head := "memory"
			if did != "" {
				head = opts.Styles.OK.Render(did)
			}
			table.Row(head, opts.Styles.Muted.Render(m.ID.String()))
			for i, line := range cli.Lines(m.Text) {
				l := ""
				if i == 0 {
					l = label("text")
				}
				table.Row(l, line)
			}
			whose := string(m.Scope)
			switch {
			case by != "":
				whose = by
			case m.AgentID != nil:
				whose += " " + m.AgentID.String()
			case m.SessionID != nil:
				whose += " " + m.SessionID.String()
			case m.PersonID != nil:
				whose = "about someone in a chat, " + m.PersonID.String()
			}
			table.Row(label("owner"), whose)
			always := "no, found by search"
			switch {
			case m.Always:
				always = "yes, in every prompt it reaches"
			case m.PersonID != nil:
				always = "no, beside their name in the list of who is in that chat"
			}
			table.Row(label("always"), always)
			switch {
			case m.Ended && m.ValidUntil != nil:
				table.Row(label("holds"), opts.Styles.Muted.Render("ended on "+m.ValidUntil.Format(time.DateOnly)))
			case m.ValidUntil != nil:
				table.Row(label("holds"), "until "+m.ValidUntil.Format(time.DateOnly))
			}
			table.Row(label("status"), string(m.Status))
			table.Row(label("changed"), m.ChangedAt.UTC().Format("2006-01-02 15:04 UTC"))
		},
	})
}

package whoami

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/LaplacianAI/openarity/apps/cli/internal/cli"
	"github.com/LaplacianAI/openarity/apps/cli/internal/client"
	"github.com/LaplacianAI/openarity/apps/cli/internal/output/printer"
)

func New(opts *cli.Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "whoami",
		Short: "Show who the current credential authenticates as",
		Long: "Resolves the credential and asks the brain who it belongs to.\n\n" +
			"This is the quickest check that a login worked, and the only way to see\n" +
			"which teams you are in and with what role.\n\n" +
			"`-o json` is the form to script against: it carries your own user id and\n" +
			"the teams as objects, where the table renders them for reading.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}

			me, err := cli.Result(api.GetWhoamiWithResponse(cmd.Context()))
			if err != nil {
				return err
			}
			return printWhoami(opts, *me)
		},
	}
	cmd.AddCommand(newNameCmd(opts))
	return cmd
}

// newNameCmd sets the caller's own name: there is no one else to name here.
func newNameCmd(opts *cli.Options) *cobra.Command {
	var clearName bool
	cmd := &cobra.Command{
		Use:   "name <your name>",
		Short: "Set the name agents and your teams call you by",
		Long: "What agents call you where a chat app does not give your name, and what\n" +
			"your teams see beside your email. It wins over the name your sign-in gives,\n" +
			"until you clear it. Only your own: an admin names no one who signs in.\n\n" +
			"An email address, a number and your sign-in id are refused, as agents never\n" +
			"call anyone by one.",
		Example: "  oa whoami name \"Priya Nair\"\n  oa whoami name --clear",
		RunE: func(cmd *cobra.Command, args []string) error {
			var body client.UpdateWhoamiJSONRequestBody
			switch {
			case clearName && len(args) > 0:
				return errors.New("give a name or --clear, not both: --clear goes back to the one from your sign-in")
			case len(args) > 1:
				whole := strings.Join(args, " ")
				flagsEnd := ""
				if strings.HasPrefix(whole, "-") {
					flagsEnd = "-- "
				}
				return fmt.Errorf("a name with a space goes in quotes: oa whoami name %s%s", flagsEnd, cli.ShellWord(whole))
			case !clearName && len(args) == 0:
				return errors.New("give a name, in quotes when it has a space, or --clear to go back to the one from your sign-in")
			case !clearName:
				body.Name = &args[0]
			}

			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}
			me, err := cli.Result(api.UpdateWhoamiWithResponse(cmd.Context(), body))
			if err != nil {
				return err
			}
			return printName(opts, *me)
		},
	}
	cmd.Flags().BoolVar(&clearName, "clear", false, "go back to the name your sign-in gives")
	return cmd
}

// printName says what the caller is called now, or in full for a script.
func printName(o *cli.Options, me client.Whoami) error {
	said := "You have no name now: the token you are signed in with gives none. Agents may call you \"someone\" until you set one, or use one that has it."
	switch {
	case me.Name != nil && me.NameChosen:
		said = fmt.Sprintf("You are %s now.", cli.SafeName(*me.Name))
	case me.Name != nil:
		said = fmt.Sprintf("You are %s, the name your sign-in gives.", cli.SafeName(*me.Name))
	}
	return o.Out.Print(viewOf(me), printer.Options{Table: func(table *printer.Table) { table.Row(said) }})
}

func viewOf(me client.Whoami) whoamiView {
	view := whoamiView{
		Kind:    string(me.Kind),
		Subject: me.Subject,
		ID:      me.ID.String(),
		Teams:   make([]teamView, 0, len(me.Teams)),
	}

	if me.Issuer != nil {
		view.Issuer = *me.Issuer
	}
	if me.Email != nil {
		view.Email = string(*me.Email)
	}
	if me.Name != nil {
		view.Name = *me.Name
	}
	view.NameChosen = me.NameChosen

	for _, team := range me.Teams {
		view.Teams = append(view.Teams, teamView{
			ID:   team.ID.String(),
			Name: team.Name,
			Role: team.Role,
		})
	}

	return view
}

func printWhoami(o *cli.Options, me client.Whoami) error {
	view := viewOf(me)

	return o.Out.Print(view, printer.Options{
		Table: func(table *printer.Table) {
			table.Row(o.Styles.Label.Render("kind"), o.Styles.Value.Render(view.Kind))
			if view.Name != "" {
				table.Row(o.Styles.Label.Render("name"), o.Styles.Value.Render(cli.SafeName(view.Name)))
			} else {
				table.Row(o.Styles.Label.Render("name"), o.Styles.Warn.Render("none: agents may call you \"someone\""))
				table.Row("", o.Styles.Muted.Render("set it with: oa whoami name \"Your Name\""))
			}
			table.Row(o.Styles.Label.Render("subject"), o.Styles.Value.Render(view.Subject))
			table.Row(o.Styles.Label.Render("id"), o.Styles.Muted.Render(view.ID))

			if view.Issuer != "" {
				table.Row(o.Styles.Label.Render("issuer"), o.Styles.Value.Render(view.Issuer))
			}
			if view.Email != "" {
				table.Row(o.Styles.Label.Render("email"), o.Styles.Value.Render(view.Email))
			}

			if len(view.Teams) == 0 {
				table.Row(o.Styles.Label.Render("teams"), o.Styles.Muted.Render("none"))
				return
			}

			for i, team := range view.Teams {
				label := ""
				if i == 0 {
					label = o.Styles.Label.Render("teams")
				}
				table.Row(label, o.Styles.Value.Render(team.Name)+" "+
					o.Styles.Muted.Render("("+team.Role+")"))
			}
		},
	})
}

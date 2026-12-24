package channels

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/LaplacianAI/openarity/apps/cli/internal/cli"
	"github.com/LaplacianAI/openarity/apps/cli/internal/client"
	"github.com/LaplacianAI/openarity/apps/cli/internal/output/printer"
)

func newDevicesCmd(opts *cli.Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "devices",
		Short: "The computers linked to the team's app, and signing one out",
		Long: "A team's app channel (provider device) is where its people talk to its\n" +
			"agents from their own computers. Each person links theirs from the app,\n" +
			"and each has a key of its own.\n\n" +
			"With channel:write in the team you see everyone's and can sign any of\n" +
			"them out; without it, your own.",
	}

	cmd.AddCommand(
		newDevicesListCmd(opts),
		newDevicesRemoveCmd(opts),
	)
	return cmd
}

// deviceView is a device as oa prints it: what the brain sends as null comes
// to the client as a zero value, and a script should see it as absent.
type deviceView struct {
	ID          uuid.UUID   `json:"id" yaml:"id"`
	Name        string      `json:"name" yaml:"name"`
	Platform    string      `json:"platform" yaml:"platform"`
	AppVersion  string      `json:"app_version" yaml:"app_version"`
	Owner       deviceOwner `json:"owner" yaml:"owner"`
	Status      string      `json:"status" yaml:"status"`
	LinkedAt    time.Time   `json:"linked_at" yaml:"linked_at"`
	LastSeenAt  time.Time   `json:"last_seen_at" yaml:"last_seen_at"`
	SignedOutAt *time.Time  `json:"signed_out_at" yaml:"signed_out_at"`
	SignedOutBy *string     `json:"signed_out_by" yaml:"signed_out_by"`
}

type deviceOwner struct {
	UserID uuid.UUID `json:"user_id" yaml:"user_id"`
	Name   string    `json:"name" yaml:"name"`
	Email  *string   `json:"email" yaml:"email"`
}

func viewOfDevice(d client.Device) deviceView {
	v := deviceView{
		ID: d.ID, Name: d.Name, Platform: string(d.Platform), AppVersion: d.AppVersion, Status: string(d.Status),
		Owner:    deviceOwner{UserID: d.Owner.UserID, Name: d.Owner.Name},
		LinkedAt: d.LinkedAt, LastSeenAt: d.LastSeenAt,
	}
	if d.Owner.Email != "" {
		v.Owner.Email = &d.Owner.Email
	}
	if !d.SignedOutAt.IsZero() {
		v.SignedOutAt = &d.SignedOutAt
	}
	if d.SignedOutBy != "" {
		v.SignedOutBy = &d.SignedOutBy
	}
	return v
}

// platforms are the systems by the name a person calls them.
var platforms = map[string]string{"macos": "Mac", "windows": "Windows", "linux": "Linux", "ios": "iPhone or iPad", "android": "Android"}

func (v deviceView) platform() string {
	if name, ok := platforms[v.Platform]; ok {
		return name
	}
	return cli.Safe(v.Platform)
}

// state is what a person wants to know of a device: when it was last at work,
// or that it was signed out, by whom.
func (v deviceView) state(now time.Time) string {
	if v.SignedOutAt == nil {
		return "seen " + ago(now, v.LastSeenAt)
	}
	by := ""
	if v.SignedOutBy != nil {
		by = " by " + cli.Safe(*v.SignedOutBy)
	}
	return "signed out " + ago(now, *v.SignedOutAt) + by
}

// ago is how long ago something was, as a person says it.
func ago(now, then time.Time) string {
	d := now.Sub(then)
	for _, unit := range []struct {
		long time.Duration
		name string
	}{{24 * time.Hour, "day"}, {time.Hour, "hour"}, {time.Minute, "minute"}} {
		if n := int(d / unit.long); n > 0 {
			if n > 1 {
				unit.name += "s"
			}
			return fmt.Sprintf("%d %s ago", n, unit.name)
		}
	}
	return "just now"
}

// devicesList is `oa channels devices list` for the team and channel as they
// were typed, quoted where a shell needs it.
func devicesList(args []string) string {
	return "oa channels devices list " + cli.ShellWord(args[0]) + " " + cli.ShellWord(args[1])
}

func newDevicesListCmd(opts *cli.Options) *cobra.Command {
	var (
		paging cli.Paging
		search string
		status string
	)

	cmd := &cobra.Command{
		Use:     "list <team> <channel>",
		Aliases: []string{"ls"},
		Short:   "List the computers linked to the team's app",
		Long: "Newest first, linked or signed out, with whose each is and when it was\n" +
			"last seen. With channel:write you see everyone's, else your own.\n\n" +
			"--search finds a computer by its name, or its owner's name or email.\n" +
			"--status keeps only the linked ones, or only the signed-out ones:\n\n" +
			"    oa channels devices list platform \"Openarity app\" --search lee\n" +
			"    oa channels devices list platform \"Openarity app\" --status linked",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			params := &client.ListDevicesParams{}
			more := devicesList(args)
			if q := strings.TrimSpace(search); q != "" {
				params.Q = &q
				more += " --search " + cli.ShellWord(q)
			}
			if cmd.Flags().Changed("status") {
				s := client.ListDevicesParamsStatus(strings.ReplaceAll(strings.ToLower(strings.TrimSpace(status)), "-", "_"))
				if !s.Valid() {
					return fmt.Errorf("--status is linked or signed-out, not %q", status)
				}
				params.Status = &[]client.ListDevicesParamsStatus{s}
				more += " --status " + strings.ReplaceAll(string(s), "_", "-")
			}

			api, team, channel, err := channelOf(cmd, opts, args[0], args[1])
			if err != nil {
				return err
			}
			params.Limit, params.Cursor = paging.Values()
			page, err := cli.Result(api.ListDevicesWithResponse(cmd.Context(), team, channel, params))
			if err != nil {
				return err
			}

			now := time.Now()
			views := make([]deviceView, 0, len(page.Items))
			for _, d := range page.Items {
				views = append(views, viewOfDevice(d))
			}
			return cli.PrintPage(opts, cli.Page[deviceView]{
				Items:      views,
				NextCursor: page.NextCursor,
				Empty:      "no computers",
				More:       more,
				Row: func(table *printer.Table, v deviceView) {
					table.Row(opts.Styles.Value.Render(cli.Safe(v.Name)), cli.Safe(v.Owner.Name), v.platform(),
						opts.Styles.Muted.Render(v.state(now)), opts.Styles.Muted.Render(v.ID.String()))
				},
			})
		},
	}

	cmd.Flags().StringVar(&search, "search", "", "only those whose name, or owner's name or email, holds this")
	cmd.Flags().StringVar(&status, "status", "", "only the linked ones, or the signed-out ones: linked or signed-out")
	paging.Flags(cmd)
	return cmd
}

func newDevicesRemoveCmd(opts *cli.Options) *cobra.Command {
	return &cobra.Command{
		Use:     "remove <team> <channel> <computer>",
		Aliases: []string{"rm"},
		Short:   "Sign a computer out of the team's app",
		Long: "Each argument takes a name or an id. For a lost computer: its key opens\n" +
			"nothing from now on, and what was asked for on it is told to stop, with\n" +
			"what its agents handed on. What was said there stays in the chat.\n\n" +
			"Its owner may, and anyone with channel:write in the team. The owner can\n" +
			"link it again from the app.\n\n" +
			"    oa channels devices remove platform \"Openarity app\" \"Lee's MacBook Pro\"",
		Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, team, channel, err := channelOf(cmd, opts, args[0], args[1])
			if err != nil {
				return err
			}
			device, err := cli.ResolveDevice(cmd.Context(), api, team, channel, args[2], devicesList(args))
			if err != nil {
				return err
			}
			if err := cli.NoContent(api.SignOutDeviceWithResponse(cmd.Context(), team, channel, device.ID)); err != nil {
				return err
			}
			// The computer as the brain has it, and whose: a name may be more
			// than one person's, and only one of them has just lost theirs.
			which, whose := device.ID.String(), "its owner"
			if device.Name != "" {
				which, whose = cli.Safe(device.Name), cli.Safe(device.Owner.Name)
			}
			return opts.Out.Print(removedDevice{ID: device.ID, ChannelID: channel, TeamID: team}, printer.Options{
				Table: func(table *printer.Table) {
					table.Row(opts.Styles.OK.Render("signed out"), opts.Styles.Value.Render(which),
						opts.Styles.Muted.Render("its key opens nothing now; "+whose+" can link it again"))
				},
			})
		},
	}
}

// removedDevice is the computer remove signed out, by its ids.
type removedDevice struct {
	ID        uuid.UUID `json:"id" yaml:"id"`
	ChannelID uuid.UUID `json:"channel_id" yaml:"channel_id"`
	TeamID    uuid.UUID `json:"team_id" yaml:"team_id"`
}

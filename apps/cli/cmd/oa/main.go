package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	_ "time/tzdata" // --tz and a team's zone load on a machine with no zone files

	"github.com/spf13/cobra"

	"github.com/LaplacianAI/openarity/apps/cli/internal/cli"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/access"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/agents"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/approvals"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/blueprints"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/channels"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/config"
	cmdcontext "github.com/LaplacianAI/openarity/apps/cli/internal/command/context"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/improvements"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/login"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/logout"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/mcpservers"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/memory"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/people"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/runs"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/schedules"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/sessions"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/setup"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/skills"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/teams"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/users"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/watchers"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/whoami"
	"github.com/LaplacianAI/openarity/apps/cli/internal/theme"
	"github.com/LaplacianAI/openarity/apps/cli/internal/ui"
)

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stdout, os.Stderr); err != nil {
		printError(os.Stderr, os.Getenv("OPENARITY_THEME"), err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	root := cli.NewRoot(stdout, stderr, commands)
	root.SetArgs(args)
	return root.ExecuteContext(ctx)
}

func commands(opts *cli.Options) []*cobra.Command {
	return []*cobra.Command{
		whoami.New(opts),
		config.New(opts),
		cmdcontext.New(opts),
		teams.New(opts),
		channels.New(opts),
		agents.New(opts),
		mcpservers.New(opts),
		access.New(opts),
		approvals.New(opts),
		improvements.New(opts),
		skills.New(opts),
		blueprints.NewExport(opts),
		blueprints.NewBuild(opts),
		blueprints.NewProposals(opts),
		setup.New(opts),
		blueprints.NewPlan(opts),
		blueprints.NewApply(opts),
		sessions.New(opts),
		runs.New(opts),
		schedules.New(opts),
		memory.New(opts),
		watchers.New(opts),
		users.New(opts),
		people.New(opts),
		login.New(opts),
		logout.New(opts),
	}
}

func printError(w io.Writer, themeName string, err error) {
	chosenTheme, _ := theme.Parse(themeName)
	fmt.Fprintln(w, ui.New(w, chosenTheme).Err.Render("oa: "+err.Error()))
}

// openarity links this Mac to its person's team, and talks to the team's agents
// from a terminal. It is the app's first shape, and stays as the way to try the
// app without its window.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/apps/device/internal/link"
)

const usage = `openarity talks to your team's agents from this Mac.

  openarity link <server>   link this Mac to your team, in the browser
  openarity say <words>     say something, and hear the answer
  openarity listen          hear what comes with nothing asked, until ctrl+C
  openarity unlink          sign this Mac out

`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	t := terminal{out: os.Stdout, in: bufio.NewReader(os.Stdin), asks: isTerminal(os.Stdin) && isTerminal(os.Stdout), system: mac{}}
	if err := t.run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		stop()
		os.Exit(1) //nolint:gocritic // stop has run
	}
}

// system is what this command needs of the computer it runs on.
type system interface {
	// Name is what its owner calls it.
	Name(ctx context.Context) string
	// Browse opens an address in the person's browser.
	Browse(ctx context.Context, address string) error
}

type mac struct{}

func (mac) Name(ctx context.Context) string {
	if out, err := exec.CommandContext(ctx, "/usr/sbin/scutil", "--get", "ComputerName").Output(); err == nil {
		if name := strings.TrimSpace(string(out)); name != "" {
			return name
		}
	}
	name, _ := os.Hostname()
	return strings.TrimSuffix(name, ".local")
}

func (mac) Browse(ctx context.Context, address string) error {
	return exec.CommandContext(ctx, "/usr/bin/open", address).Run() //nolint:gosec // an address made here, of a server the person named
}

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// version is the app's, as it was built.
func version() string {
	if b, ok := debug.ReadBuildInfo(); ok && b.Main.Version != "" && b.Main.Version != "(devel)" {
		return b.Main.Version[:min(len(b.Main.Version), 40)]
	}
	return "development"
}

// terminal is a person at a terminal.
type terminal struct {
	out    io.Writer
	in     *bufio.Reader
	asks   bool // whether they can be asked something here
	system system
}

func (t terminal) run(ctx context.Context, args []string) error {
	what, rest := "", ""
	if len(args) > 0 {
		what, rest = args[0], strings.TrimSpace(strings.Join(args[1:], " "))
	}
	switch {
	case what == "link" && rest != "":
		return t.link(ctx, rest)
	case what == "say" && rest != "":
		return t.say(ctx, rest)
	case what == "listen" && rest == "":
		return t.listen(ctx)
	case what == "unlink" && rest == "":
		return t.unlink(ctx)
	case what == "" || what == "help" || what == "-h" || what == "--help":
		fmt.Fprint(t.out, usage)
		return nil
	}
	return errors.New(strings.TrimSpace(usage))
}

func (t terminal) link(ctx context.Context, address string) error {
	server, err := agents.Server(address)
	if err != nil {
		return err
	}
	if was, err := keys.Load(); err == nil {
		return fmt.Errorf("this Mac is linked to %s already. To link it to another team, sign it out first: openarity unlink", was.Team)
	}
	got, err := link.Run(ctx, server, link.Device{Name: t.system.Name(ctx), Platform: "macos", Version: version()}, func(address string) error {
		fmt.Fprintln(t.out, "Your browser is open. Press “Link this Mac” there.")
		return t.system.Browse(ctx, address)
	})
	if err != nil {
		return err
	}
	// The key first: a Mac that cannot keep it is not linked.
	c := agents.New(server, got.Key)
	if err := keys.Save(keys.Link{Server: server, Team: got.Team, Device: got.Name, Key: got.Key}); err != nil {
		_ = c.SignOut(context.WithoutCancel(ctx))
		return err
	}
	fmt.Fprintf(t.out, "linked  %s to %s\n", clean(got.Name), clean(got.Team))
	if self, err := c.Self(ctx); err == nil {
		fmt.Fprintln(t.out, whoAnswers(self.Bots))
	}
	return nil
}

// whoAnswers is whom they can talk to, and how: "Just talk, and Helper answers.
// Say “Coder” or “Research” first to turn to them, and “Helper” to come back."
func whoAnswers(bots []agents.Bot) string {
	hears, names := "", []string(nil)
	for _, b := range bots {
		if b.Word == "" {
			hears = clean(b.Agent)
		} else {
			names = append(names, "“"+clean(b.Word)+"”")
		}
	}
	var out []string
	if hears != "" {
		out = append(out, "Just talk, and "+hears+" answers.")
	}
	if n := len(names); n > 0 {
		turn := "Say " + names[0]
		if n > 1 {
			turn = "Say " + strings.Join(names[:n-1], ", ") + " or " + names[n-1]
		}
		if turn += " first to turn to them"; hears != "" {
			turn += ", and “" + hears + "” to come back"
		}
		out = append(out, turn+".")
	}
	if len(out) == 0 {
		return "Nobody answers there yet: an admin adds agents to the app's channel."
	}
	return strings.Join(out, " ")
}

// linked is this Mac's link and its client.
func linked() (keys.Link, *agents.Client, error) {
	l, err := keys.Load()
	if errors.Is(err, keys.ErrNone) {
		return l, nil, errors.New("this Mac is not linked yet: openarity link <your server>")
	}
	if err != nil {
		return l, nil, err
	}
	return l, agents.New(l.Server, l.Key), nil
}

func (t terminal) say(ctx context.Context, words string) error {
	l, c, err := linked()
	if err != nil {
		return err
	}
	return t.hear(ctx, l, c, c.Say(ctx, words))
}

func (t terminal) listen(ctx context.Context) error {
	l, c, err := linked()
	if err != nil {
		return err
	}
	if err := t.hear(ctx, l, c, c.Listen(ctx, 0)); ctx.Err() == nil {
		return err
	}
	return nil // they pressed ctrl+C
}

func (t terminal) unlink(ctx context.Context) error {
	l, c, err := linked()
	if err != nil {
		return err
	}
	// The server first: a key that is only forgotten here still opens the chat.
	if err := c.SignOut(ctx); err != nil {
		return fmt.Errorf("%s was not told, so this Mac is still linked: %w", clean(l.Team), err)
	}
	if err := keys.Forget(); err != nil {
		return err
	}
	fmt.Fprintf(t.out, "signed out  this Mac of %s\n", clean(l.Team))
	return nil
}

// ended is an error of a chat, in words for the person. A Mac that was signed
// out forgets its key: it opens nothing.
func ended(l keys.Link, err error) error {
	out := new(agents.SignedOutError)
	if !errors.As(err, &out) {
		return err
	}
	if err := keys.Forget(); err != nil {
		return err
	}
	when := ""
	if !out.At.IsZero() {
		when = " " + on(time.Now(), out.At.Local())
	}
	if out.By != "" {
		when += " by " + clean(out.By)
	}
	return fmt.Errorf("refused  This Mac was signed out of %s%s. Link it again: openarity link %s", clean(l.Team), when, strings.TrimPrefix(l.Server, "https://"))
}

// on is when something was, as a person says it: "today at 14:05".
func on(now, then time.Time) string {
	if now.Format(time.DateOnly) == then.Format(time.DateOnly) {
		return "today at " + then.Format("15:04")
	}
	return "on " + then.Format("2 January at 15:04")
}

// openarity links this Mac to its person's team, and talks to the team's agents
// from a terminal. It is the app's first shape, and stays as the way to try the
// app without its window.
package main

import (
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

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/apps/device/internal/local"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
	"github.com/LaplacianAI/openarity/apps/device/internal/shell"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

const usage = `openarity talks to your team's agents from this Mac.

  openarity link <server>    link this Mac to your team, in the browser
  openarity say "<words>"    say something, and hear the answer
  openarity listen           hear what comes with nothing asked, until ctrl+C
  openarity work             have them work in the app you came from, and answer
                             what they ask, until ctrl+C
  openarity unlink           sign this Mac out
  openarity unlink --force   forget the link, though the server cannot be told

`

func main() {
	if len(os.Args) > 2 && os.Args[1] == guards {
		os.Exit(local.Guard(os.Args[2:], os.Stdin))
	}
	if len(os.Args) == 2 && os.Args[1] == "sees" { // the window asks whether one that starts now may take pictures
		if !(mac{}).MaySee() {
			os.Exit(1)
		}
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	t := terminal{out: os.Stdout, system: mac{}}
	if isTerminal(os.Stdin) && isTerminal(os.Stdout) {
		t.typed = typing(os.Stdin)
	}
	run := func(do func()) { do() }
	command := strings.TrimSpace(strings.Join(os.Args[1:], " "))
	if command == "work" || command == "run" || command == quietly {
		run = withHands
	}
	var err error
	if run(func() {
		if command == "run" || command == quietly {
			err = runs(ctx, t.system, os.Stdin, os.Stdout, command == quietly)
			return
		}
		err = t.run(ctx, os.Args[1:])
	}); err != nil {
		if !errors.Is(err, errShort) {
			fmt.Fprintln(os.Stderr, tame(err.Error()))
		}
		stop()
		os.Exit(1) //nolint:gocritic // stop has run
	}
}

// system is what this command needs of the computer it runs on.
type system interface {
	shell.System
	// Hands work its other apps, until done.
	Hands() (on act.Computer, done func())
	// Microphone is what it hears by, or none.
	Microphone() speech.Microphone
	// Voice is what it reads something out by, or none.
	Voice() (providers.Voices, speech.Speaker)
}

type mac struct{}

func (mac) Platform() string { return "macos" }

func (mac) Name(ctx context.Context) string {
	if out, err := exec.CommandContext(ctx, "/usr/sbin/scutil", "--get", "ComputerName").Output(); err == nil {
		if name := strings.TrimSpace(string(out)); name != "" {
			return name
		}
	}
	name, _ := os.Hostname()
	return strings.TrimSuffix(name, ".local")
}

func (mac) Locale(ctx context.Context) string {
	out, _ := exec.CommandContext(ctx, "/usr/bin/defaults", "read", "-g", "AppleLocale").Output()
	return strings.TrimSpace(string(out))
}

func (mac) Browse(ctx context.Context, address string) error {
	return exec.CommandContext(ctx, "/usr/bin/open", address).Run() //nolint:gosec // an address made here, of a server the person named
}

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// released is the version that build.sh was given, if any.
var released string

// version is the app's, as it was built.
func version() string {
	if released != "" && released != "0.0.0" {
		return released
	}
	if b, ok := debug.ReadBuildInfo(); ok && b.Main.Version != "" && b.Main.Version != "(devel)" {
		return b.Main.Version[:min(len(b.Main.Version), 40)]
	}
	return "development"
}

// terminal is a person at a terminal.
type terminal struct {
	out    io.Writer
	typed  *typed // what they type; nil where nobody can be asked, as in a script
	system system
}

// errShort is that something they asked for is not done, which they have read
// already.
var errShort = errors.New("not all of it is done")

func (t terminal) run(ctx context.Context, args []string) error {
	what, rest := "", ""
	if len(args) > 0 {
		what, rest = args[0], strings.TrimSpace(strings.Join(args[1:], " "))
	}
	if isHelp(what) || len(args) > 1 && isHelp(args[1]) {
		what = "help"
	}
	switch {
	case what == "link" && rest != "":
		return t.link(ctx, rest)
	case what == "say" && rest != "":
		return t.say(ctx, rest)
	case what == "listen" && rest == "":
		return t.listen(ctx)
	case what == "work" && rest == "":
		return t.work(ctx)
	case what == "unlink" && (rest == "" || rest == "--force"):
		return t.unlink(ctx, rest != "")
	case what == "" || what == "help":
		fmt.Fprint(t.out, usage)
		return nil
	}
	return errors.New(strings.TrimSpace(usage))
}

// isHelp is whether a word asks for help. Further on in what they say it is a
// word like any other: "what does ls -h do".
func isHelp(word string) bool { return word == "-h" || word == "--help" }

func (t terminal) link(ctx context.Context, address string) error {
	server, err := agents.Server(address)
	if err != nil {
		return err
	}
	switch was, err := keys.Load(); {
	case err == nil:
		return fmt.Errorf("this Mac is linked to %s already. To link it to another team, sign it out first: openarity unlink", clean(was.Team))
	case !errors.Is(err, keys.ErrNone): // it may be linked, and a new key would lose that one
		return err
	}
	l, err := shell.Link(ctx, t.system, server, version(), func(page string, not error) {
		says := "Your browser opens. Press “Link this Mac” there."
		if not != nil {
			says = "Your browser did not open. Open this page in it, and press “Link this Mac” there:\n" + page
		}
		fmt.Fprintln(t.out, says)
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(t.out, "linked  %s to %s\n", clean(l.Device), clean(l.Team))
	if self, err := agents.New(l.Server, l.Key).Self(ctx); err == nil {
		fmt.Fprintln(t.out, shell.WhoAnswers(self.Bots))
	}
	return nil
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
	s, key := t.screen(c), agents.NewKey()
	err = s.follow(ctx, func(after int64) agents.Heard { return c.Say(ctx, agents.Words{Key: key, Text: words}, after) })
	switch {
	case ctx.Err() != nil:
		return errors.New(`the answer goes on without you. To hear the rest: openarity listen. To stop it: openarity say "stop"`)
	case err != nil:
		return ended(l, err)
	case s.short:
		return errShort
	}
	return nil
}

func (t terminal) listen(ctx context.Context) error {
	l, c, err := linked()
	if err != nil {
		return err
	}
	// It has no end but theirs: ctrl+C.
	err = t.screen(c).follow(ctx, func(after int64) agents.Heard { return c.Listen(ctx, after) })
	if ctx.Err() != nil {
		return nil //nolint:nilerr // they stopped it, which is no error
	}
	return ended(l, err)
}

// lost says that the server is not there for now.
func (s *screen) lost(err error) {
	s.close()
	fmt.Fprintln(s.t.out, "(the connection is lost, and tried again: "+clean(err.Error())+")")
}

func (t terminal) unlink(ctx context.Context, force bool) error {
	l, c, err := linked()
	if err != nil {
		return err
	}
	// The server first: a key that is only forgotten here still opens the chat.
	told := c.SignOut(ctx)
	if told != nil && !force {
		return fmt.Errorf("%s was not told, so this Mac is still linked: %w. If that server is gone for good: openarity unlink --force", clean(l.Team), told)
	}
	if err := keys.Forget(); err != nil {
		return err
	}
	says := "signed out  this Mac of %s\n"
	if told != nil {
		says = "forgotten  the link to %s, which was not told. If it is still there, an admin has to sign this Mac out\n"
	}
	fmt.Fprintf(t.out, says, clean(l.Team))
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
	return fmt.Errorf("refused  %s Link it again: openarity link %s", shell.Ended("This Mac", l, out), strings.TrimPrefix(l.Server, "https://"))
}

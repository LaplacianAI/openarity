package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/shell"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// work lets the team's agents work at this Mac as they are asked to. It is the app with
// this terminal in place of its window: what they type goes to the agents, or answers
// what they are asked, and it is about the app they were in before they came here.
func (t terminal) work(ctx context.Context) error {
	if t.typed == nil {
		return errors.New("nobody could be asked here: start it in a terminal")
	}
	if _, _, err := linked(); err != nil {
		return err
	}
	if !t.system.Allowed() {
		return errors.New("macOS does not let this terminal use other apps yet. " +
			"Allow it in System Settings, under Privacy & Security, Accessibility, and start this again")
	}
	on, done := t.system.Hands()
	defer done()
	ctx, quit := context.WithCancel(ctx)
	defer quit()
	paper := newPaper(t.out)
	defer paper.close()
	t.out = paper
	here, err := on.Front(ctx)
	if err != nil { // an agent could say yes to itself in it
		return fmt.Errorf("it cannot be told which window this is: %w", err)
	}
	f := &face{t: t, quit: quit, wrote: map[int]int{}}
	s := shell.New(shell.Options{ // by the rules alone: the small model is the app's
		System: t.system, Hands: on, Own: func(app act.App) bool { return app == here }, Mind: understand.Window{},
		Called: "Mac", Folder: folder(), Version: version(), Show: f.show,
	})
	go f.hears(ctx, s)
	if err := s.Run(ctx); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.why
}

// folder is where this app keeps what they chose.
func folder() string {
	at, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(at, "Openarity")
}

// face is a terminal in place of a window: it writes what is new of what is on show.
type face struct {
	t    terminal
	quit func()

	mu    sync.Mutex
	was   shell.Shows
	wrote map[int]int // how much of each entry
	at    int         // the entry whose line goes on, or 0
	in    string      // how far its lines are set in, to stand beside the name
	puts  []put       // each time that the question which is open was written
	reply int         // the one they typed something to last
	allow []string    // the apps they were told they may still allow, and "" for this computer
	why   error       // why it is over, if they did not end it
}

type put struct {
	ask int
	at  time.Time
}

func (f *face) show(now shell.Shows) {
	f.mu.Lock()
	defer f.mu.Unlock()
	was := f.was
	f.was = now
	switch {
	case now.Linked == nil && was.Linked != nil:
		f.why = errors.New(now.Why + " Link it again: openarity link " + strings.TrimPrefix(was.Linked.Server, "https://"))
		f.quit()
		return
	case now.Linked != nil && now.Linked.Person != "" && (was.Linked == nil || was.Linked.Person == ""):
		f.line(now.Linked.Answers + "\nThey may use this Mac for as long as this runs, and ask before anything is sent, deleted or paid for. " +
			"What you type is about the app you were in before you came here. To stop everything: stop. To end this: ctrl+C.")
	}
	if now.Lost && !was.Lost {
		f.line("(your team cannot be reached, and is tried again)")
	}
	for _, e := range now.Talk {
		f.entry(e)
	}
	if now.Kept != "" && was.Kept != now.Kept {
		f.line("(“" + shell.Clean(now.Kept) + "” reached nobody. To send it again: again)")
	}
	switch {
	case now.Ask == nil:
		if was.Ask != nil && !slices.ContainsFunc(f.puts, func(p put) bool { return p.ask == f.reply }) {
			f.line("(That is not asked any more.)")
		}
		f.puts = nil
	case was.Ask == nil || was.Ask.ID != now.Ask.ID:
		if !now.Ask.Again {
			f.puts = nil
			f.t.typed.flush() // what stands there by now is no answer to it
		}
		f.ask(*now.Ask)
		f.puts = append(f.puts, put{now.Ask.ID, time.Now()})
	}
	if !now.Busy {
		f.close()
	}
}

// entry writes what is new of something said or done.
func (f *face) entry(e shell.Entry) {
	from, known := f.wrote[e.ID]
	if e.Kind == shell.Said || e.Kind == shell.Now || known && (e.Kind != shell.Agent || len(e.Text) == from) {
		return // they typed it, it is told once it is done, or it is written
	}
	f.wrote[e.ID] = len(e.Text)
	switch e.Kind {
	case shell.Agent:
		if f.at != e.ID {
			f.close()
			f.in, f.at = f.t.name(e.Who), e.ID
		}
		fmt.Fprint(f.t.out, beside(e.Text[from:], f.in))
	case shell.Step:
		f.line("  ✓ " + e.Text)
	case shell.Note:
		says := strings.TrimSpace(e.Title + ". " + e.Text)
		if e.Title == "" {
			says = e.Text
		}
		switch e.Do {
		case shell.DoApp:
			says += " To let them: allow " + e.Of
			f.allow = append(f.allow, e.Of)
		case shell.DoMay:
			says += " To let them: allow"
			f.allow = append(f.allow, "")
		}
		f.line("(" + strings.ReplaceAll(says, "\n", "\n ") + ")") // set in, as an agent may have written it
	case shell.Said, shell.Now:
	}
}

func (f *face) line(text string) {
	f.close()
	fmt.Fprintln(f.t.out, shell.Tame(text))
}

// close ends the line that goes on, if one does.
func (f *face) close() {
	if f.at != 0 {
		fmt.Fprintln(f.t.out)
		f.at = 0
	}
}

// ask writes a question, with all that goes along where its title has not all of it.
func (f *face) ask(q shell.Ask) {
	var b strings.Builder
	b.WriteString("? ")
	if q.Again {
		b.WriteString("It changed. ")
	}
	b.WriteString(shell.Clean(q.Title) + "\n")
	for _, p := range q.Body {
		first, more := p.What+": ", strings.Repeat(" ", len(p.What)+2)
		if p.What == "" { // no text of a mail looks like who gets it
			first, more = "| ", "| "
		}
		b.WriteString("    " + first + strings.ReplaceAll(p.Text, "\n", "\n    "+more) + "\n")
	}
	if q.Small != "" {
		b.WriteString("    " + q.Small + "\n")
	}
	f.line(b.String() + "  yes, no, or what to change:")
}

// begunIn is how long before its end a line may have been begun. What changed since is
// not what they answered to.
const begunIn = 1500 * time.Millisecond

// saw is the question they had read as they began a line that ended at a time, or 0, and
// how long it was there by the end of it.
func (f *face) saw(ended time.Time) (ask int, forMS int64) {
	for i, p := range f.puts {
		if i == 0 && !p.at.After(ended) || i > 0 && ended.Sub(p.at) >= begunIn {
			ask, forMS = p.ask, ended.Sub(p.at).Milliseconds()
		}
	}
	return ask, forMS
}

// hears gives what they type to the app, until ctx ends or they type no more.
func (f *face) hears(ctx context.Context, s *shell.Shell) {
	for {
		text, ok := f.t.typed.next(ctx)
		if !ok {
			f.quit()
			return
		}
		f.does(ctx, s, strings.TrimSpace(text), time.Now())
	}
}

func (f *face) does(ctx context.Context, s *shell.Shell, text string, ended time.Time) {
	f.mu.Lock()
	ask, forMS := f.saw(ended)
	kept := f.was.Kept != ""
	if ask != 0 {
		f.reply = ask
	}
	app := slices.IndexFunc(f.allow, func(app string) bool { return strings.EqualFold(text, strings.TrimSpace("allow "+app)) })
	d := shell.Does{Do: shell.DoSay, Text: text, Ask: ask, MS: forMS}
	switch {
	case ask != 0 || text == "":
	case kept && strings.EqualFold(text, "again"):
		d = shell.Does{Do: shell.DoAgain}
	case app >= 0 && f.allow[app] == "":
		d = shell.Does{Do: shell.DoMay, Yes: true}
	case app >= 0:
		d = shell.Does{Do: shell.DoApp, Text: f.allow[app], Yes: true}
	}
	f.mu.Unlock()
	s.Do(ctx, d)
}

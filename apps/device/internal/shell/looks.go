package shell

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/watch"
)

// looksAt are the eyes of what is looked for on this computer (watch.Eyes). They go by what they let agents use,
// touch nothing and ask them nothing. One goroutine uses them.
type looksAt struct {
	*Shell
	folders map[string]*watch.Folder // by their watcher
	told    map[string]string        // why one cannot be looked at, as they were told
	apps    map[string]act.App       // whose window was seen last for each that looks at one
	slow    map[string]int           // how often one after the other a window was too slow to say what is in it
}

// slowMost is how often that is for them to be told. Once is nothing: an app may be busy.
const slowMost = 5

var _ watch.Eyes = looksAt{}

func (s *Shell) looksAt() looksAt {
	return looksAt{s, map[string]*watch.Folder{}, map[string]string{}, map[string]act.App{}, map[string]int{}}
}

var (
	errNotLent = errors.New("agents may not use this computer")
	// errLocked is a window while the computer is locked. A Mac gives the frame of one then, and nothing in it. What
	// changes meanwhile is seen as they are back: it is compared with the last look before.
	errLocked = errors.New("this computer is locked")
)

func (l looksAt) Look(ctx context.Context, w agents.Watcher) (lines []string, err error) {
	if !l.lent() {
		return nil, errNotLent
	}
	switch w.Source {
	case "window":
		lines, err = l.window(ctx, w)
	case "folder":
		if l.folders[w.ID] == nil {
			l.folders[w.ID] = &watch.Folder{}
		}
		lines, err = l.folders[w.ID].Look(w.Place, time.Now())
	default:
		err = watch.PlaceError("this version of the app cannot look at such a thing yet")
	}
	if ctx.Err() == nil {
		l.lookedAt(w.ID, err)
		l.tells(w, err)
	}
	return lines, err
}

// window is what the window of an app says. One that was locked while it was read is not to be gone by either.
func (l looksAt) window(ctx context.Context, w agents.Watcher) ([]string, error) {
	if locked, _ := l.o.Away(); locked {
		return nil, errLocked
	}
	app, lines, err := act.Lines(ctx, l.o.Hands, w.Place, person{l.Shell, ctx}.Uses)
	if locked, _ := l.o.Away(); locked {
		return nil, errLocked
	}
	if l.slow[w.ID]++; !errors.Is(err, act.ErrSlow) {
		delete(l.slow, w.ID)
	}
	if err == nil {
		l.apps[w.ID] = app
	}
	return lines, err
}

// May is that agents may use this computer still, and the app whose window it was. That one may be closed by now.
// It changes nothing: the server may take none of it. The app is back once a run is here (person.Comes).
func (l looksAt) May(w agents.Watcher) bool {
	return l.lent() && (w.Source != "window" || person{Shell: l.Shell}.Uses(l.apps[w.ID]))
}

// tells them once why one cannot be looked at, where that does not end by itself. An app that is closed may be
// opened, and a private window be left.
func (l looksAt) tells(w agents.Watcher, err error) {
	place := new(watch.PlaceError)
	switch {
	case err == nil:
		delete(l.told, w.ID)
	case act.Unusable(err), errors.Is(err, act.ErrMute), l.slow[w.ID] >= slowMost, errors.As(err, place):
		if why := sentence(Clean(err.Error())) + "."; l.told[w.ID] != why {
			l.told[w.ID] = why
			e := Entry{Title: "“" + Clean(w.Name) + "” cannot look", Text: why}
			var no act.NotAllowedError
			if errors.As(err, &no) {
				e.Do, e.Of = DoApp, Clean(string(no))
			}
			l.note(e)
		}
	}
}

func (l looksAt) Matters(ctx context.Context, w agents.Watcher, came, went []string) bool {
	if w.Source == "folder" {
		came, went = watch.Names(came, went)
	}
	return l.o.Wanted == nil || l.o.Wanted(ctx, w.Objective, w.Place, came, went)
}

// Found tells them that a watcher found something, and who sees to it, or why nobody does.
func (l looksAt) Found(w agents.Watcher, what string, b agents.Begun, why error) {
	name := "“" + Clean(w.Name) + "”"
	l.change(l.isBack)
	switch {
	case why != nil:
		l.note(Entry{Title: name + " found something, but nothing began", Text: sentence(Clean(why.Error())) + "."})
	case b.Outcome == agents.Capped:
		l.note(Entry{Title: name + " found something, but nothing began", Text: "Your team’s agents have done as much as they may in an hour. It is tried again every few minutes."})
	case b.Run == "":
		l.note(Entry{Title: name + " found something, but nothing began", Text: notBegun(b.Outcome)})
	default:
		l.note(Entry{Title: fmt.Sprintf("%s found something. %s looks into it", name, orAgent(w.Agent)), Text: cutTo(Clean(what), 200)})
	}
}

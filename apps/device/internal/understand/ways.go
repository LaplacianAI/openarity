package understand

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// Mind is all that the app makes by itself of something said to an agent. With the
// window switched off nothing goes the way it went before either, as a window goes
// along after that.
type Mind struct {
	Window
	Ways *Ways // or none
}

// Way is as that of Ways.
func (m Mind) Way(app, said string) []act.Went {
	if m.Off || m.Ways == nil {
		return nil
	}
	return m.Ways.Way(app, said)
}

// Keep is as that of Ways. What cannot be written is known until the program ends.
func (m Mind) Keep(app, said string, went []act.Went) {
	if m.Ways != nil {
		_ = m.Ways.Keep(app, said, went)
	}
}

// Ways is how things went that a person said before: what their agent began with, each
// step with nobody asked and nothing written. Asked the same again it is done at once,
// and the agent goes on from there.
//
// Of what they said only the beginning is kept, up to the last word that something
// went by, with a * for a name in it: "reply to * that", of "Reply to Dana that Friday
// works". So it is known for Priya as well, and what they wanted written is nowhere.
type Ways struct {
	file string // where they are kept, or nowhere

	mu  sync.Mutex
	all []way // the newest last
}

type way struct {
	App  string     `json:"app"` // that they said it in, or none where any will do
	Said string     `json:"said"`
	More bool       `json:"more,omitempty"` // whether they went on after that
	Went []act.Went `json:"went"`
	Last time.Time  `json:"last"`
}

const (
	keptFor  = 60 * 24 * time.Hour // since it went so the last time
	waysMost = 500
	wentMost = 4 // more is a job of its own, which may well go another way
	nameMost = 3 // words
	anyName  = "*"
)

var (
	// joins lead on to what they want written or done: "reply to Dana that it works".
	joins = strings.Fields("that and please")
	// narrows say more of what is meant: "Dana in the design channel", "Dana's calendar".
	narrows = strings.Fields("to of in on for from at with about by as or into onto under over after before 's")
)

// OpenWays is what was kept in a file, or nothing yet. With no file they are kept as
// long as the program runs.
func OpenWays(file string) (*Ways, error) {
	w := &Ways{file: file}
	if file == "" {
		return w, nil
	}
	b, err := os.ReadFile(file) //nolint:gosec // the app's own
	if errors.Is(err, fs.ErrNotExist) {
		return w, nil
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(b, &w.all) // what makes no sense is learned anew
	return w, nil
}

// Way is how it went when they said this in an app before, or none.
func (w *Ways) Way(app, said string) []act.Went {
	w.mu.Lock()
	defer w.mu.Unlock()
	at, names := w.find(app, wordsOf(said))
	if at < 0 {
		return nil
	}
	out := slices.Clone(w.all[at].Went)
	for i := range out {
		if slices.Equal(out[i].Names, []string{anyName}) {
			out[i].Names = names
		}
	}
	return out
}

// Keep notes how it went. With nothing that was done, how it went before is forgotten.
func (w *Ways) Keep(app, said string, went []act.Went) error {
	all := wordsOf(said)
	now, ok := wayOf(app, all, went)
	w.mu.Lock()
	defer w.mu.Unlock()
	old := time.Now().Add(-keptFor)
	before, _ := w.find(app, all)
	for i := len(w.all) - 1; i >= 0; i-- {
		k := w.all[i]
		if k.Last.Before(old) || len(went) == 0 && i == before || ok && k.App == now.App && k.Said == now.Said && k.More == now.More {
			w.all = slices.Delete(w.all, i, i+1)
		}
	}
	if ok {
		w.all = append(w.all, now)
		w.all = w.all[max(0, len(w.all)-waysMost):]
	}
	return w.save()
}

// Forget is that nothing is known any more.
func (w *Ways) Forget() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.all = nil
	return w.save()
}

// save writes all of it, for this person alone to read.
func (w *Ways) save() error {
	if w.file == "" {
		return nil
	}
	b, err := json.Marshal(w.all)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(w.file), ".ways") // which only they may read
	if err != nil {
		return err
	}
	_, err = tmp.Write(b)
	if err = errors.Join(err, tmp.Close()); err == nil {
		err = os.Rename(tmp.Name(), w.file)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

// find is the place of the way that something said in an app goes, or -1, and what may
// be the name in it. Of several it is the one that has most of the words.
func (w *Ways) find(app string, said []string) (at int, names []string) {
	at, most := -1, 0
	for i, k := range w.all {
		if k.App != "" && k.App != app || time.Since(k.Last) > keptFor {
			continue
		}
		if got, n := k.fits(said); n > most {
			at, most, names = i, n, got
		}
	}
	return at, names
}

// fits is what may be the name in something said, the longest first, and how many of
// the other words are those of k. That is none where it is not said so.
func (k way) fits(said []string) (names []string, others int) {
	kept := strings.Fields(k.Said)
	star := slices.Index(kept, anyName)
	if star < 0 {
		if k.begins(said, kept) {
			others = len(kept)
		}
		return nil, others
	}
	for n := nameMost; n > 0; n-- {
		if end := star + n; end <= len(said) && isName(said[star:end]) && k.begins(slices.Concat(said[:star], []string{anyName}, said[end:]), kept) {
			names, others = append(names, together(said[star:end])), len(kept)-1
		}
	}
	return names, others
}

// begins is whether something said begins as what is kept, and goes on after that, or
// does not, as it did then.
func (k way) begins(said, kept []string) bool {
	if len(said) < len(kept) || !slices.Equal(said[:len(kept)], kept) {
		return false
	}
	if rest := said[len(kept):]; k.More {
		return goesOn(rest)
	}
	return len(said) == len(kept)
}

// goesOn is whether some words are what they want written or done, and say no more of
// where.
func goesOn(rest []string) bool {
	return len(rest) > 0 && !slices.Contains(narrows, rest[0]) && !slices.Contains(joins, rest[0])
}

// wayOf is how something said went, as it is kept, or false where that is nothing to go
// by the next time.
func wayOf(app string, said []string, went []act.Went) (way, bool) {
	k := way{App: app, Last: time.Now()}
	named := make([]bool, len(said)) // the words that something went by
	from, to, last := 0, 0, 0        // the name among them, and after the last of them
	for _, did := range went {
		at, n := nameIn(said, did.Names[0])
		if did.Kind == screen.Row || did.Kind == screen.Link { // of a list or a page, where others stand the next time
			if n == 0 || to > 0 && (at != from || at+n != to) {
				break
			}
			from, to, did.Names = at, at+n, []string{anyName}
		}
		for i := range n {
			named[at+i], last = true, max(last, at+n)
		}
		k.Went = append(k.Went, did)
	}
	if len(k.Went) == 0 || len(went) > wentMost {
		return k, false
	}
	if k.Went[0].Kind == "" {
		k.App = "" // an app or a site comes up from anywhere
	}
	end := len(said)
	if k.More = last > 0 && slices.ContainsFunc(said[last:], tells); k.More {
		joined := slices.Contains(joins, said[last])
		if end = last; joined {
			end++
		}
		// "Reply to Priya", with her mail open, went by no name and says one, as "reply all" does.
		if !goesOn(said[end:]) || to == 0 && !joined {
			return k, false
		}
	}
	other := 0 // what tells something and nothing went by: "answer", and not a name as well
	for i := range end {
		if !named[i] && tells(said[i]) {
			other++
		}
	}
	kept := said[:end]
	if to > 0 {
		kept = slices.Concat(said[:from], []string{anyName}, said[to:end])
	}
	k.Said = strings.Join(kept, " ")
	return k, other <= 1 && k.Said != anyName
}

// nameIn is where in something said the name of a thing stands, and how many words of
// it: the longest that it is called or begins with. n is 0 where it was not named.
func nameIn(said []string, thing string) (at, n int) {
	for n := min(nameMost, len(said)); n > 0; n-- {
		for at := range len(said) - n + 1 {
			if name := said[at : at+n]; isName(name) && screen.Fits(thing, together(name)) > screen.Within {
				return at, n
			}
		}
	}
	return 0, 0
}

// isName is whether some words may be a name: "to Dana" is none.
func isName(said []string) bool { return tells(said[0]) && tells(said[len(said)-1]) }

// tells is whether a word says something of what is meant.
func tells(w string) bool { return w != "'s" && !words.Small(w) }

// wordsOf is the words of something said, with the end of "Dana's" as one of its own.
func wordsOf(said string) []string {
	var out []string
	for _, w := range words.Of(said) {
		if of, ok := strings.CutSuffix(w, "'s"); ok && of != "" {
			out = append(out, of, "'s")
			continue
		}
		out = append(out, w)
	}
	return out
}

// together is words of wordsOf as they are written.
func together(said []string) string { return strings.ReplaceAll(strings.Join(said, " "), " 's", "'s") }

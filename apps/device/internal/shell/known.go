package shell

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/session"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

const (
	knownMost  = 200 // names that are kept
	knownTold  = 40  // of these whoever listens is told, those that came up last first
	newMost    = 3   // names that are offered of one line
	letterMost = 60  // letters of one: some who listen take no more

	// namesMost is how many names whoever listens is told: no provider takes more. windowKept of
	// these are held for the window in front. Told too many, a model hears some that nobody said.
	namesMost  = 50
	windowKept = 20
)

// sameName is whether two are one name, however they are written.
func sameName(a, b string) bool { return words.Fold(a) == words.Fold(b) }

// names are those they want to be written right, that which came up last first.
func (c *choices) names() []Known {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.Names)
}

// knows keeps a name, as the one that came up last.
func (c *choices) knows(name Known) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Names = append([]Known{name}, slices.DeleteFunc(slices.Clone(c.Names), func(k Known) bool { return sameName(k.Name, name.Name) })...)
	return c.keep()
}

func (c *choices) forgets(name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Names = slices.DeleteFunc(slices.Clone(c.Names), func(k Known) bool { return k.Name == name })
	return c.keep()
}

// cameUp is that they said something: the names in it are those that came up last. mends are those
// that were heard otherwise.
func (c *choices) cameUp(said string, mends ...understand.Mend) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var in, not []Known
	for _, k := range c.Names {
		for _, m := range mends {
			if sameName(m.Name, k.Name) {
				k.Times++
			}
		}
		if understand.Has(said, k.Name) {
			in = append(in, k)
		} else {
			not = append(not, k)
		}
	}
	if all := slices.Concat(in, not); !slices.Equal(all, c.Names) {
		c.Names = all
		return c.keep()
	}
	return nil
}

func (c *choices) asHeard() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.AsHeard
}

func (c *choices) setAsHeard(yes bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.AsHeard = yes
	return c.keep()
}

// spells is what they said with their names as they write them (understand.Spell), and which of these
// were heard otherwise: their own and each word of it, those they can turn to, and those on their
// list. What stands in the window in front, or is an app of this computer, is a name as it is, and what
// is quick to do is none.
func (s *Shell) spells(said, front string) (string, []understand.Mend) {
	said = strings.TrimSpace(said)
	if said == "" || s.choices.asHeard() || understand.Quickly(said) != understand.None {
		return said, nil
	}
	me := oneName(s.o.Me)
	s.mu.Lock()
	theirs, apps := slices.Concat([]string{me}, strings.Fields(me), s.called), slices.Clone(s.apps)
	s.mu.Unlock()
	for _, k := range s.choices.names() {
		theirs = append(theirs, k.Name)
	}
	return understand.Spell(said, slices.DeleteFunc(theirs, noName), apps, front)
}

// standing are the mends that are at their place in a text, which may be a part of what was said.
func standing(text string, mends []understand.Mend) []understand.Mend {
	letters := []rune(text)
	return slices.DeleteFunc(slices.Clone(mends), func(m understand.Mend) bool {
		return m.At > len(letters) || !strings.HasPrefix(string(letters[m.At:]), m.Name)
	})
}

// names are what may come up now: their own, those they can turn to, those they want to be written
// right, and what stands in the window in front, which has some places held for it. While they are asked something the window is left
// out, and what is a yes to that: a button's name is one.
func (s *Shell) names(ctx context.Context) []string {
	s.mu.Lock()
	on, called, yes := s.s, slices.Clone(s.called), ""
	asked := s.open != nil
	if asked {
		yes = s.open.shown[len(s.open.shown)-1].q.Yes
	}
	s.mu.Unlock()
	var names []string
	add := func(name string) {
		if name != "" && !slices.ContainsFunc(names, func(n string) bool { return sameName(n, name) }) {
			names = append(names, name)
		}
	}
	add(oneName(s.o.Me))
	for _, name := range called {
		add(name)
	}
	kept := s.choices.names()
	for _, k := range kept[:min(len(kept), knownTold)] {
		if !asked || !act.Yes(k.Name, yes) {
			add(k.Name)
		}
	}
	if on != nil && !asked { // the window has its places, and the rest what it leaves
		first := min(len(names), namesMost-windowKept)
		rest := slices.Clone(names[first:])
		names = names[:first]
		for _, name := range on.Names(ctx, namesMost-first) {
			add(name)
		}
		for _, name := range rest {
			add(name)
		}
	}
	names = names[:min(len(names), namesMost)]
	if on != nil {
		on.Tells(names)
	}
	return names
}

// noName is whether whoever listens must not be told that: it is an answer, or something quick to do,
// or has no letter.
func noName(name string) bool {
	return act.Untold(name) || understand.Quickly(name) != understand.None || strings.IndexFunc(name, unicode.IsLetter) < 0
}

// learns keeps a name, or tells why it cannot be one here. fixed is that it was heard otherwise.
func (s *Shell) learns(name string, fixed bool) (why string) {
	k := Known{Name: oneName(name)}
	all := s.choices.names()
	at := slices.IndexFunc(all, func(is Known) bool { return sameName(is.Name, k.Name) })
	switch {
	case k.Name == "":
		return ""
	case noName(k.Name):
		return "“" + k.Name + "” is an answer or a number, so it can’t be a name here: it would be heard where nobody said it."
	case utf8.RuneCountInString(k.Name) > letterMost:
		return "That is too long for a name."
	case at < 0 && len(all) >= knownMost:
		return "The list is full. Take a name away that you don’t need."
	}
	if at >= 0 {
		k.Fixed, k.Times = all[at].Fixed, all[at].Times
	}
	if fixed {
		k.Fixed = time.Now().Format(time.DateOnly)
	}
	s.kept(s.choices.knows(k))
	return ""
}

// know is that a name is on their list from now on, or is not.
func (s *Shell) know(d Does) {
	why := ""
	if d.Yes {
		why = s.learns(d.Text, false)
	} else {
		s.kept(s.choices.forgets(d.Text))
	}
	s.change(func() { s.unknown = why; s.offers() })
}

// righting is a line on show that they put right: which it is, what was heard, and whether that
// went out.
type righting struct {
	id    string
	heard string
	mends []understand.Mend // the names in it that were heard otherwise
	went  bool
}

// rights is that they put right what was heard. While they still write, the names that are new in it
// are on show. Once that is done it goes out, and the names they want kept are.
func (s *Shell) rights(ctx context.Context, d Does) {
	text := strings.TrimSpace(d.Text)
	s.mu.Lock()
	for _, e := range s.now.Talk {
		if strconv.Itoa(e.ID) == d.By && (e.Kind == Said || e.Do == DoSay) {
			s.righting = righting{id: d.By, heard: e.Text, mends: e.Mends, went: e.Kind == Said}
			if e.Do == DoSay { // which is on show since it did not go out
				s.righting.heard = e.Of
			}
		}
	}
	is := s.righting
	s.mu.Unlock()
	if is.id != d.By {
		is = righting{} // it is not known any more what that was
	}
	names := s.newNames(is.heard, text)
	if !d.Yes {
		s.change(func() { s.now.Right = &Right{Of: d.By, Names: names} })
		return
	}
	why := ""
	for _, name := range d.Names {
		if slices.Contains(names, name) { // which they saw
			why = cmp.Or(why, s.learns(name, true))
		}
	}
	if why != "" {
		s.change(func() {
			s.notes(Entry{Title: "Not remembered", Text: why})
			s.outlives = s.ids // as what they put right begins anew
		})
	}
	s.change(func() { s.now.Right, s.righting = nil, righting{}; s.offers() })
	s.quiet()
	on, team, _ := s.session()
	if on != nil && is.went && text != "" && text != is.heard {
		on.TakeBack(is.heard) // also where the correction is quick ("wait", "go back")
	}
	// A name that they left in it as it was written for them is still no name that they said.
	mends := understand.Still(text, is.mends)
	switch {
	case text == "" || is.went && text == is.heard:
	case is.went && on != nil && understand.Quickly(text) == understand.None:
		s.change(func() { s.begins(text, false, mends...) })
		go func() { s.wentWrong(team, on.Meant(team, text, is.heard, heardAs(text, mends))) }()
	default:
		go s.says(ctx, text, false, mends)
	}
}

// heardAs is how a line was heard, for whoever sends it.
func heardAs(text string, mends []understand.Mend) session.HeardAs {
	if len(mends) == 0 {
		return ""
	}
	return session.HeardAs(understand.Heard(text, mends))
}

// mended is what is mended in a line that did not go out, and that they send all the same.
func (s *Shell) mended(text string) []understand.Mend {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.now.Talk {
		if e.Do == DoSay && e.Of == text {
			return e.Mends
		}
	}
	return nil
}

// newNames are the names in what they meant that were heard otherwise, and that nobody knows yet.
func (s *Shell) newNames(heard, meant string) []string {
	s.mu.Lock()
	all := append(slices.Clone(s.called), oneName(s.o.Me))
	s.mu.Unlock()
	for _, k := range s.choices.names() {
		all = append(all, k.Name)
	}
	names := slices.DeleteFunc(understand.NewNames(heard, meant), func(name string) bool {
		return noName(name) || slices.ContainsFunc(all, func(k string) bool { return sameName(k, name) })
	})
	return names[:min(len(names), newMost)]
}

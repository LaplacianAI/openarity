package shell

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// choices are what they chose, kept in a file of this app's folder.
type choices struct {
	mu   sync.Mutex
	path string // none where nothing is kept
	lost bool   // what they chose before cannot be read

	Apps map[string]choice `json:"apps"` // by name, those they were asked about
	For  string            `json:"for"`  // the team whose agents may use them
	Off  bool              `json:"off"`  // agents may not use this computer

	Models providers.Chosen `json:"models"` // who does the smaller jobs

	// Spots are the places they were at, those they were at last first.
	Spots []spot `json:"spots,omitempty"`
	// Names are those they want to be written right, that which came up last first. They are
	// theirs, whichever team this computer is linked to.
	Names []Known `json:"names,omitempty"`
	// AsHeard is that a name is left as it was heard, also where it sounds like one of theirs.
	AsHeard bool `json:"asHeard,omitempty"`
	// Way is how much they are asked, Until when that holds if not for good, and Before what it was.
	Way    Way       `json:"way,omitempty"`
	Until  time.Time `json:"until,omitzero"`
	Before Way       `json:"before,omitempty"`
	// Keeps is how many minutes of the screen are kept, or none before they chose.
	Keeps *int `json:"keeps,omitempty"`
	// Moments is that agents are told what came and went between two looks.
	Moments bool `json:"moments,omitempty"`
	// EndsWithApp is that nothing is looked for here any more once they quit the app.
	EndsWithApp bool `json:"endsWithApp,omitempty"`
	// momentsOn is when they switched that on, if this app was open then.
	momentsOn time.Time
}

type choice struct {
	May   bool   `json:"may"`
	Since string `json:"since"`
	Sees  *bool  `json:"sees,omitempty"` // agents may see its window; none before they were asked
}

// loadChoices is what was chosen before. Where that cannot be read nobody knows what they
// said no to, so agents use nothing until they switch that on again.
func loadChoices(folder string) *choices {
	c := &choices{Apps: map[string]choice{}}
	if folder == "" {
		return c
	}
	c.path = filepath.Join(folder, "choices.json")
	b, err := os.ReadFile(c.path)
	if errors.Is(err, fs.ErrNotExist) {
		return c
	}
	if err == nil {
		err = json.Unmarshal(b, c)
	}
	if err != nil || c.Apps == nil {
		c.Apps, c.Off, c.Models, c.lost = map[string]choice{}, true, providers.Chosen{}, true
	}
	c.Spots = slices.DeleteFunc(c.Spots, func(s spot) bool { return len(s.Said) == 0 || s.App == "" && s.Address == "" })
	return c
}

// goFor is that this computer is linked to a team. What another one's agents may use is
// for them alone.
func (c *choices) goFor(team string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.For != "" && c.For != team {
		c.Apps, c.Spots = map[string]choice{}, nil // whose agents would be told of them
		c.Way, c.Until, c.Before = "", time.Time{}, ""
	}
	c.For = team // kept with the next choice
}

// of is what they said about an app, and whether they did.
func (c *choices) of(app string) (may, asked bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, asked := c.Apps[app]
	return a.May, asked
}

// sees is what they said about seeing an app, and whether they did.
func (c *choices) sees(app string) (yes, asked bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	is := c.Apps[app].Sees
	return is != nil && *is, is != nil
}

func (c *choices) setSees(app string, yes bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, asked := c.Apps[app]
	if !asked {
		return nil // nobody may use it, so nobody sees it
	}
	a.Sees = &yes
	c.Apps[app] = a
	return c.keep()
}

func (c *choices) set(app string, may bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if was, asked := c.Apps[app]; !asked || was.May != may {
		c.Apps[app] = choice{may, time.Now().Format(time.DateOnly), was.Sees}
	}
	return c.keep()
}

func (c *choices) setOff(off bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Off = off
	return c.keep()
}

// spots are the places they were at, those they were at last first.
func (c *choices) spots() []spot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.Spots)
}

// used is that they are at a place that is kept, and which it is, or none.
func (c *choices) used(h act.Home) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	at := slices.IndexFunc(c.Spots, func(s spot) bool { return s.App == h.App && s.Address == h.Address })
	if at < 0 {
		return 0, nil
	}
	is := c.Spots[at]
	c.Spots = slices.Insert(slices.Delete(slices.Clone(c.Spots), at, at+1), 0, is)
	return is.ID, c.keep()
}

// goesTo keeps that something they said is about a place, and not about the wrong one, if there was
// one. It is which place that is.
func (c *choices) goesTo(h act.Home, said string, wrong int) (id int, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	all := []spot{}
	is := spot{Home: h}
	for _, s := range c.Spots {
		id = max(id, s.ID)
		if s.App == h.App && s.Address == h.Address {
			is = s
			is.Called = h.Called
			continue
		}
		if s.ID == wrong {
			if s.Said = slices.DeleteFunc(slices.Clone(s.Said), func(before string) bool { return words.Same(before, said) }); len(s.Said) == 0 {
				continue
			}
		}
		all = append(all, s)
	}
	if is.ID == 0 {
		is.ID = id + 1
	}
	is.Said = append(slices.DeleteFunc(slices.Clone(is.Said), func(before string) bool { return words.Same(before, said) }), said)
	is.Said = is.Said[max(0, len(is.Said)-saidMost):]
	all = append([]spot{is}, all...)
	c.Spots = all[:min(len(all), spotsMost)]
	return is.ID, c.keep()
}

// settles is that a place is an app, or, with none, that it is forgotten.
func (c *choices) settles(id int, app string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Spots = slices.Clone(c.Spots)
	at := slices.IndexFunc(c.Spots, func(s spot) bool { return s.ID == id })
	switch {
	case at < 0:
		return nil
	case app == "":
		c.Spots = slices.Delete(c.Spots, at, at+1)
	default:
		is := &c.Spots[at]
		is.Home, is.Said = act.Home{App: app}, slices.Clone(is.Said)
		if same := slices.IndexFunc(c.Spots, func(s spot) bool { return s.ID != id && s.Home == is.Home }); same >= 0 {
			for _, said := range c.Spots[same].Said { // one place, and all that is about it
				if !slices.ContainsFunc(is.Said, func(s string) bool { return words.Same(s, said) }) {
					is.Said = append([]string{said}, is.Said...)
				}
			}
			is.Said = is.Said[max(0, len(is.Said)-saidMost):]
			c.Spots = slices.Delete(c.Spots, same, same+1)
		}
	}
	return c.keep()
}

func (c *choices) models() providers.Chosen {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.Models
}

func (c *choices) setModels(to providers.Chosen) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Models = to
	return c.keep()
}

// apps are those they were asked about, by name.
func (c *choices) apps() []App {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := []App{}
	for _, name := range slices.SortedFunc(maps.Keys(c.Apps), func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }) {
		a := c.Apps[name]
		out = append(out, App{Name: name, May: a.May, Since: a.Since, Sees: a.Sees != nil && *a.Sees, Seen: a.Sees != nil})
	}
	return out
}

// keep writes the file, all of it or nothing. The lock is held.
func (c *choices) keep() error {
	if c.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	folder := filepath.Dir(c.path)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return fmt.Errorf("keeping what you chose: %w", err)
	}
	f, err := os.CreateTemp(folder, ".choices-*") // for this person alone
	if err != nil {
		return fmt.Errorf("keeping what you chose: %w", err)
	}
	_, err = f.Write(append(b, '\n'))
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), c.path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return fmt.Errorf("keeping what you chose: %w", err)
	}
	return nil
}

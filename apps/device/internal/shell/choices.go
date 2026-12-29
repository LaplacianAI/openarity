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
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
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

	// Homes is where their mail is, their calendar and their chat, as far as it is known.
	Homes map[understand.Place]act.Home `json:"homes,omitempty"`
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
	return c
}

// goFor is that this computer is linked to a team. What another one's agents may use is
// for them alone.
func (c *choices) goFor(team string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.For != "" && c.For != team {
		c.Apps = map[string]choice{}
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

// home is where something of theirs is, if that is known.
func (c *choices) home(of understand.Place) (act.Home, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	h, is := c.Homes[of]
	return h, is
}

func (c *choices) setHome(of understand.Place, h act.Home) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Homes == nil {
		c.Homes = map[understand.Place]act.Home{}
	}
	c.Homes[of] = h
	return c.keep()
}

func (c *choices) forgetHome(of understand.Place) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.Homes, of)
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

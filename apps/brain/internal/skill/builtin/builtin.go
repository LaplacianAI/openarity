// Package builtin holds the skills the brain ships: Anthropic's docx, xlsx,
// pptx and pdf, written here by deployment/sandbox/vendor-skills from the same
// commit the standard room image copies their scripts from. A team adds one by
// importing builtin:<name>, and syncs it like any other import.
package builtin

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/LaplacianAI/openarity/apps/brain/internal/skill"
)

// Prefix starts a built-in skill's source: builtin:docx.
const Prefix = "builtin:"

//go:embed docx xlsx pptx pdf
var files embed.FS

// Skill is one built-in skill as the brain ships it.
type Skill struct {
	Name          string
	Description   string
	Compatibility string
	License       string
	// SHA names this version: a hash over every file's path and contents. An
	// added skill whose recorded SHA differs has an update.
	SHA     string
	Entries []skill.Entry
}

// Source is what a team imports to add it.
func (s Skill) Source() string { return Prefix + s.Name }

var catalog = mustLoad(files)

// All is every built-in skill, by name.
func All() []Skill { return catalog }

// Find is the built-in skill a source or a bare name names.
func Find(name string) (Skill, bool) {
	name = strings.TrimPrefix(name, Prefix)
	for _, s := range catalog {
		if s.Name == name {
			return s, true
		}
	}
	return Skill{}, false
}

// Names lists the built-in skills, for a message naming what exists.
func Names() []string {
	out := make([]string, len(catalog))
	for i, s := range catalog {
		out[i] = s.Name
	}
	return out
}

// mustLoad reads every directory as a skill. The files are part of the binary,
// so one that does not parse is a build mistake, and the tests load them.
func mustLoad(fsys fs.FS) []Skill {
	skills, err := load(fsys)
	if err != nil {
		panic(err)
	}
	return skills
}

func load(fsys fs.FS) ([]Skill, error) {
	dirs, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	var out []Skill
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		s, err := loadOne(fsys, d.Name())
		if err != nil {
			return nil, fmt.Errorf("built-in skill %s: %w", d.Name(), err)
		}
		out = append(out, s)
	}
	return out, nil
}

func loadOne(fsys fs.FS, name string) (Skill, error) {
	var entries []skill.Entry
	h := sha256.New()
	err := fs.WalkDir(fsys, name, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(p, name+"/")
		sum := sha256.Sum256(data)
		h.Write([]byte(rel))
		h.Write([]byte{0})
		h.Write(sum[:])
		entries = append(entries, skill.Entry{Path: path.Clean(rel), Data: data})
		return nil
	})
	if err != nil {
		return Skill{}, err
	}

	dir, err := skill.Assemble(entries)
	if err != nil {
		return Skill{}, err
	}
	m := dir.Manifest
	if m.Name != name {
		return Skill{}, fmt.Errorf("its SKILL.md names the skill %q", m.Name)
	}
	if m.Compatibility == nil || m.License == nil {
		return Skill{}, fmt.Errorf("its SKILL.md must state compatibility and license")
	}
	return Skill{
		Name: m.Name, Description: m.Description, Compatibility: *m.Compatibility, License: *m.License,
		SHA: hex.EncodeToString(h.Sum(nil)), Entries: entries,
	}, nil
}

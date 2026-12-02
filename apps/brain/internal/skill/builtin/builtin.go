// Package builtin holds the skills the brain ships: Anthropic's docx, xlsx,
// pptx and pdf, written here by deployment/sandbox/vendor-skills from the same
// commit the standard room image copies their scripts from. A team adds one by
// importing builtin:<name>, and syncs it like any other import.
package builtin

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/LaplacianAI/openarity/apps/brain/internal/skill"
)

const (
	// Kind is a built-in skill's source, as the skills table records it.
	Kind = "builtin"
	// Prefix starts what a team imports to add one: builtin:docx.
	Prefix = Kind + ":"
)

//go:embed docx xlsx pptx pdf
var files embed.FS

// Skill is one built-in skill as the brain ships it.
type Skill struct {
	Name          string
	Description   string
	Compatibility string
	License       string
	// SHA names this version: a hash over every file's path and contents. An
	// added skill whose recorded SHA differs is not the version shipped.
	SHA string

	entries []skill.Entry
}

// Source is what a team imports to add it.
func (s Skill) Source() string { return Prefix + s.Name }

// Entries are its files, SKILL.md among them, copied so a caller may keep or
// change them without touching what every other team is given.
func (s Skill) Entries() []skill.Entry {
	out := make([]skill.Entry, len(s.entries))
	for i, e := range s.entries {
		out[i] = skill.Entry{Path: e.Path, Data: bytes.Clone(e.Data)}
	}
	return out
}

// catalog is loaded once, when the brain starts: the files are part of the
// binary, so one that does not load is a build mistake, and the tests load it.
var catalog = mustLoad(files)

// All is every built-in skill, by name.
func All() []Skill { return slices.Clone(catalog) }

// Parse reads a built-in source, builtin:<name>, as the name it names. Any
// other source names nothing: the name is empty and ok is false.
func Parse(source string) (name string, ok bool) {
	name, ok = strings.CutPrefix(source, Prefix)
	if !ok || name == "" {
		return "", false
	}
	return name, true
}

// Find is the built-in skill with this name.
func Find(name string) (Skill, bool) {
	i := slices.IndexFunc(catalog, func(s Skill) bool { return s.Name == name })
	if i < 0 {
		return Skill{}, false
	}
	return catalog[i], true
}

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
		entries = append(entries, skill.Entry{Path: rel, Data: data})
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
		return Skill{}, errors.New("its SKILL.md must state compatibility and license")
	}
	return Skill{
		Name: m.Name, Description: m.Description, Compatibility: *m.Compatibility, License: *m.License,
		SHA: hex.EncodeToString(h.Sum(nil)), entries: entries,
	}, nil
}

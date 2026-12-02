package builtin

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// sandbox is the image's copy, vendored from the same commit by the same
// script. These tests read it from the repository.
const sandbox = "../../../../../deployment/sandbox/skills"

const compatibility = "compatibility: Needs the Standard room image and a workspace.\n"

func TestTheBrainShipsTheFourSkills(t *testing.T) {
	t.Parallel()

	if got, want := Names(), []string{"docx", "pdf", "pptx", "xlsx"}; !slices.Equal(got, want) {
		t.Fatalf("Names() = %v, want %v", got, want)
	}
	for _, s := range All() {
		if s.Compatibility != "Needs the Standard room image and a workspace." || s.License == "" || len(s.SHA) != 64 {
			t.Errorf("%s: compatibility %q, license %q, sha %q", s.Name, s.Compatibility, s.License, s.SHA)
		}
		if found, ok := Find(s.Source()); !ok || found.Name != s.Name {
			t.Errorf("Find(%q) = %v, %v", s.Source(), found.Name, ok)
		}
	}
	if _, ok := Find("builtin:gone"); ok {
		t.Error("Find found a skill the brain does not ship")
	}
}

// The text a run reads and the scripts it runs come from one commit, and the
// brain's SKILL.md is upstream's with exactly the two changes NOTICE names.
func TestTheBrainsCopyMatchesTheImagesCommit(t *testing.T) {
	t.Parallel()

	upstream, err := os.ReadFile(filepath.Join(sandbox, "UPSTREAM"))
	if err != nil {
		t.Fatal(err)
	}
	commit := regexp.MustCompile(`(?m)^commit ([0-9a-f]{40})$`).FindSubmatch(upstream)
	if commit == nil {
		t.Fatalf("UPSTREAM names no commit:\n%s", upstream)
	}

	for _, s := range All() {
		t.Run(s.Name, func(t *testing.T) {
			t.Parallel()
			ours := map[string][]byte{}
			for _, e := range s.Entries {
				ours[e.Path] = e.Data
			}
			if !bytes.Contains(ours["NOTICE"], commit[1]) {
				t.Errorf("NOTICE does not name the image's commit %s", commit[1])
			}

			theirs, err := os.ReadDir(filepath.Join(sandbox, s.Name))
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range theirs {
				if f.IsDir() {
					continue
				}
				want, err := os.ReadFile(filepath.Join(sandbox, s.Name, f.Name()))
				if err != nil {
					t.Fatal(err)
				}
				got, ok := ours[f.Name()]
				switch {
				case !ok:
					t.Errorf("%s is in the image but not the brain", f.Name())
				case f.Name() == "SKILL.md":
					if un := unchanged(t, got, s.Name); !bytes.Equal(un, want) {
						t.Error("SKILL.md differs from the image's by more than the compatibility line and the preface")
					}
				case !bytes.Equal(got, want):
					t.Errorf("%s differs from the image's", f.Name())
				}
			}
		})
	}
}

// unchanged takes the two openarity changes back out of a SKILL.md, failing if
// either is missing.
func unchanged(t *testing.T, md []byte, name string) []byte {
	t.Helper()
	text := string(md)
	if !strings.Contains(text, "\n"+compatibility+"---\n") {
		t.Fatalf("%s: no compatibility line closing the frontmatter", name)
	}
	text = strings.Replace(text, compatibility, "", 1)

	head, body, ok := strings.Cut(text[len("---\n"):], "\n---\n")
	preface := "\n> In openarity this skill's scripts are in `/opt/openarity/skills/" + name + "`."
	if !ok || !strings.HasPrefix(body, preface) {
		t.Fatalf("%s: the body does not open with the preface naming its directory", name)
	}
	_, rest, _ := strings.Cut(body[1:], "\n")
	return []byte("---\n" + head + "\n---\n" + rest)
}

// The version names the content: any change to any file, or a file's name,
// is a new SHA, and the same files are the same SHA.
func TestTheSHANamesTheContent(t *testing.T) {
	t.Parallel()

	md := "---\nname: one\ndescription: One.\nlicense: MIT\ncompatibility: Any.\n---\nBody\n"
	sha := func(fsys fstest.MapFS) string {
		t.Helper()
		skills, err := load(fsys)
		if err != nil || len(skills) != 1 {
			t.Fatalf("load = %v, %v", skills, err)
		}
		return skills[0].SHA
	}
	base := fstest.MapFS{"one/SKILL.md": {Data: []byte(md)}, "one/a.md": {Data: []byte("a")}}
	same := fstest.MapFS{"one/SKILL.md": {Data: []byte(md)}, "one/a.md": {Data: []byte("a")}}
	edited := fstest.MapFS{"one/SKILL.md": {Data: []byte(md)}, "one/a.md": {Data: []byte("b")}}
	renamed := fstest.MapFS{"one/SKILL.md": {Data: []byte(md)}, "one/b.md": {Data: []byte("a")}}

	if sha(base) != sha(same) {
		t.Error("the same files gave two SHAs")
	}
	if sha(base) == sha(edited) || sha(base) == sha(renamed) {
		t.Error("a changed file kept the SHA")
	}
}

// A shipped skill must parse, be named as its directory, and say what it needs.
func TestABrokenBuiltinSkillDoesNotLoad(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		"misnamed":         "---\nname: two\ndescription: One.\nlicense: MIT\ncompatibility: Any.\n---\n",
		"no compatibility": "---\nname: one\ndescription: One.\nlicense: MIT\n---\n",
		"no license":       "---\nname: one\ndescription: One.\ncompatibility: Any.\n---\n",
		"not a manifest":   "no frontmatter",
	}
	for name, md := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := load(fstest.MapFS{"one/SKILL.md": {Data: []byte(md)}}); err == nil {
				t.Error("load accepted it")
			}
		})
	}
}

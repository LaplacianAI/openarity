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

// The image's copy and its Dockerfile, read from the repository: the brain's
// copy is only right beside them.
const (
	sandbox    = "../../../../../deployment/sandbox/skills"
	dockerfile = "../../../../../deployment/sandbox/Dockerfile"
)

// changes is changes.txt, the two edits vendor-skills makes, as the test
// reads them back.
type changes struct{ root, compatibility, preface string }

func readChanges(t *testing.T) changes {
	t.Helper()
	data, err := os.ReadFile("changes.txt")
	if err != nil {
		t.Fatal(err)
	}
	field := func(key string) string {
		m := regexp.MustCompile(`(?m)^` + key + ` (.+)$`).FindSubmatch(data)
		if m == nil {
			t.Fatalf("changes.txt sets no %s", key)
		}
		return string(m[1])
	}
	return changes{field("root"), field("compatibility"), field("preface")}
}

func TestTheBrainShipsTheFourSkills(t *testing.T) {
	t.Parallel()

	c := readChanges(t)
	var names []string
	for _, s := range All() {
		names = append(names, s.Name)
		if s.Compatibility != c.compatibility || s.License == "" || len(s.SHA) != 64 {
			t.Errorf("%s: compatibility %q, license %q, sha %q", s.Name, s.Compatibility, s.License, s.SHA)
		}
		if name, ok := Parse(s.Source()); !ok || name != s.Name {
			t.Errorf("Parse(%q) = %q, %v", s.Source(), name, ok)
		}
		if found, ok := Find(s.Name); !ok || found.SHA != s.SHA {
			t.Errorf("Find(%q) = %v, %v", s.Name, found.Name, ok)
		}
	}
	if want := []string{"docx", "pdf", "pptx", "xlsx"}; !slices.Equal(names, want) {
		t.Fatalf("All() = %v, want %v", names, want)
	}
}

// Parse takes the exact prefix and a name; Find takes only a shipped name.
func TestABuiltinSourceIsTheExactPrefixAndAName(t *testing.T) {
	t.Parallel()

	for _, bad := range []string{"", "builtin:", "BUILTIN:pdf", "github:builtin:pdf", "pdf"} {
		if name, ok := Parse(bad); ok || name != "" {
			t.Errorf("Parse(%q) = %q, true", bad, name)
		}
	}
	for _, unknown := range []string{"builtin:pdf", "PDF", " pdf", "../pdf", "pdf@main", "gone"} {
		if _, ok := Find(unknown); ok {
			t.Errorf("Find(%q) found a skill", unknown)
		}
	}
}

// A caller that changes what it was handed changes nothing for the next.
func TestTheCatalogIsNotChangedThroughWhatItHandsOut(t *testing.T) {
	t.Parallel()

	pdf, _ := Find("pdf")
	got := pdf.Entries()
	got[0].Data[0] ^= 0xff
	got[0].Path = "changed"
	all := All()
	all[0].Name = "changed"

	again, _ := Find("pdf")
	if e := again.Entries(); e[0].Path == "changed" || bytes.Equal(e[0].Data, got[0].Data) {
		t.Error("changing the entries handed out changed the catalog")
	}
	if All()[0].Name == "changed" {
		t.Error("changing All() changed the catalog")
	}
}

// The text a run reads and the scripts it runs come from one commit. The
// brain holds exactly the image's top-level files, and its SKILL.md is
// upstream's with exactly the two changes in changes.txt.
func TestTheBrainsCopyMatchesTheImagesCommit(t *testing.T) {
	t.Parallel()

	c := readChanges(t)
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
			for _, e := range s.Entries() {
				if strings.Contains(e.Path, "/") {
					t.Errorf("the brain holds %s; only top-level files belong here", e.Path)
				}
				ours[e.Path] = e.Data
			}
			if !bytes.Contains(ours["NOTICE"], commit[1]) {
				t.Errorf("NOTICE does not name the image's commit %s", commit[1])
			}

			theirs, err := os.ReadDir(filepath.Join(sandbox, s.Name))
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]bool{"NOTICE": true}
			for _, f := range theirs {
				if f.IsDir() {
					if f.Name() != "scripts" {
						t.Errorf("the image holds %s/, which neither copy has a place for", f.Name())
					}
					continue
				}
				want[f.Name()] = true
				image, err := os.ReadFile(filepath.Join(sandbox, s.Name, f.Name()))
				if err != nil {
					t.Fatal(err)
				}
				got, ok := ours[f.Name()]
				switch {
				case !ok:
					t.Errorf("%s is in the image but not the brain", f.Name())
				case f.Name() == "SKILL.md":
					if wantMD := changed(image, c, s.Name); !bytes.Equal(got, wantMD) {
						t.Error("SKILL.md is not the image's plus exactly the compatibility line and the preface")
					}
				case !bytes.Equal(got, image):
					t.Errorf("%s differs from the image's", f.Name())
				}
			}
			for p := range ours {
				if !want[p] {
					t.Errorf("%s is in the brain but not the image", p)
				}
			}
		})
	}
}

// changed is upstream's SKILL.md with the two changes made: the compatibility
// line closing the frontmatter, and the preface opening the body.
func changed(md []byte, c changes, name string) []byte {
	head, body, _ := strings.Cut(string(md)[len("---\n"):], "\n---\n")
	preface := strings.ReplaceAll(c.preface, "{dir}", c.root+"/"+name)
	return []byte("---\n" + head + "\ncompatibility: " + c.compatibility + "\n---\n\n" + preface + "\n" + body)
}

// The preface tells the model where the scripts are; the image must put them
// there.
func TestTheImageInstallsTheScriptsWhereThePrefaceSays(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile(dockerfile)
	if err != nil {
		t.Fatal(err)
	}
	if want := "COPY deployment/sandbox/skills/ " + readChanges(t).root + "/"; !bytes.Contains(data, []byte(want)) {
		t.Errorf("the Dockerfile has no %q", want)
	}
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

// A shipped skill must parse, be named as its directory, and say what it
// needs, and each refusal says which.
func TestABrokenBuiltinSkillDoesNotLoad(t *testing.T) {
	t.Parallel()

	cases := map[string]struct{ md, want string }{
		"misnamed":         {"---\nname: two\ndescription: One.\nlicense: MIT\ncompatibility: Any.\n---\n", `names the skill "two"`},
		"no compatibility": {"---\nname: one\ndescription: One.\nlicense: MIT\n---\n", "must state compatibility and license"},
		"no license":       {"---\nname: one\ndescription: One.\ncompatibility: Any.\n---\n", "must state compatibility and license"},
		"not a manifest":   {"no frontmatter", "must start with a --- line"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := load(fstest.MapFS{"one/SKILL.md": {Data: []byte(tc.md)}})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("load = %v, want an error saying %q", err, tc.want)
			}
		})
	}
}

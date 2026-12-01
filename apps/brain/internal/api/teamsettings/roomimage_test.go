package teamsettings

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	sandboxpkg "github.com/LaplacianAI/openarity/apps/brain/internal/sandbox"
)

func TestATeamThatNeverSavedIsOnLite(t *testing.T) {
	if got := decode(t, newEnv().get(t)); got.Sandbox.RoomImage != "lite" {
		t.Fatalf("room_image = %q, want lite", got.Sandbox.RoomImage)
	}
}

func TestTheRoomImageIsSavedAndShown(t *testing.T) {
	e := newEnv()
	got := decode(t, e.save(t, withSandbox(`{`+sbx+`,"room_image":"standard"}`)))
	if p := e.store.upserts[0].SandboxRoomImage; p == nil || *p != "standard" {
		t.Fatalf("saved %v, want standard", p)
	}
	if got.Sandbox.RoomImage != "standard" {
		t.Fatalf("room_image = %q, want standard", got.Sandbox.RoomImage)
	}
}

// A save that leaves the image out, of the sandbox or of anything else,
// keeps the one stored: a client that predates it cannot reset a team.
func TestASaveThatLeavesTheRoomImageOutKeepsIt(t *testing.T) {
	for name, body := range map[string]string{
		"a sandbox without it": withSandbox(`{"provider":"sandboxd","url":"https://sbx.example","keep_hours":48}`),
		"no sandbox at all":    withSandbox(""),
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv()
			id := uuid.New()
			e.storedSandbox("sandboxd", &id, ptr("https://sbx.example"))
			e.store.row.SandboxRoomImage = "standard"

			got := decode(t, e.save(t, body))
			if p := e.store.upserts[0].SandboxRoomImage; p != nil {
				t.Fatalf("sent %q, want null so the stored one stays", *p)
			}
			if got.Sandbox.RoomImage != "standard" {
				t.Fatalf("room_image = %q, want the stored standard", got.Sandbox.RoomImage)
			}
		})
	}
}

func TestABadRoomImageIsRefusedAndNothingIsSaved(t *testing.T) {
	for name, c := range map[string]struct {
		stored func(*env)
		body   string
		says   string
	}{
		"not an image": {nil, `{` + sbx + `,"room_image":"gpu"}`, "lite or standard"},
		"standard on too small a workspace": {
			nil, `{` + sbx + `,"room_image":"standard","workspace_size":{"memory_mb":512,"cpus":1,"disk_mb":1024}}`, "at least 768 MB",
		},
		"standard with an own e2b template": {
			nil, `{"provider":"e2b","api_key":"k","template":"ours","room_image":"standard"}`, "own E2B template",
		},
		"a standard team's workspace made too small": {
			func(e *env) { e.store.row.SandboxRoomImage = "standard" },
			`{"provider":"sandboxd","url":"https://sbx.example","workspace_size":{"memory_mb":512,"cpus":1,"disk_mb":1024}}`,
			"at least 768 MB",
		},
		"standard chosen for a workspace already too small": {
			func(e *env) {
				m, c, d := int32(512), int32(1), int32(1024)
				e.store.row.SandboxWorkspaceMemoryMb, e.store.row.SandboxWorkspaceCpus, e.store.row.SandboxWorkspaceDiskMb = &m, &c, &d
			},
			`{"provider":"sandboxd","url":"https://sbx.example","room_image":"standard"}`,
			"at least 768 MB",
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv()
			id := uuid.New()
			e.storedSandbox("sandboxd", &id, ptr("https://sbx.example"))
			if c.stored != nil {
				c.stored(e)
			}
			rec := e.save(t, withSandbox(c.body))
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), c.says) {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
			if len(e.store.upserts) != 0 || len(e.secrets.puts) != 0 {
				t.Fatal("a refused save wrote something")
			}
		})
	}
}

// The floor is the image's: standard at exactly its minimum, and standard
// with the provider's own size, are both saved.
func TestStandardFitsAtItsFloorAndOnTheProvidersSize(t *testing.T) {
	for name, body := range map[string]string{
		"at 768 MB":          `{` + sbx + `,"room_image":"standard","workspace_size":{"memory_mb":768,"cpus":1,"disk_mb":1024}}`,
		"the provider's own": `{` + sbx + `,"room_image":"standard","workspace_size":null}`,
	} {
		t.Run(name, func(t *testing.T) {
			if got := decode(t, newEnv().save(t, withSandbox(body))); got.Sandbox.RoomImage != "standard" {
				t.Fatalf("room_image = %q", got.Sandbox.RoomImage)
			}
		})
	}
}

// An E2B team on standard has its standard templates asked for, and read.
func TestAStandardE2BTeamAsksForItsStandardTemplate(t *testing.T) {
	e := newEnv()
	tpl := &fakeTemplates{}
	e.templates = tpl
	decode(t, e.save(t, withSandbox(`{"provider":"e2b","api_key":"e2b-key","room_image":"standard"}`)))
	if len(tpl.wants) != 1 || tpl.wants[0].image != sandboxpkg.Standard {
		t.Fatalf("asked %+v, want the standard template", tpl.wants)
	}

	decode(t, e.get(t))
	if len(tpl.readImages) != 1 || tpl.readImages[0] != sandboxpkg.Standard {
		t.Fatalf("read %v, want the standard template", tpl.readImages)
	}
}

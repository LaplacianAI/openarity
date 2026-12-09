package teamsettings

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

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

// A team with no provider may keep an image, which its rooms use once it
// has one.
func TestATeamWithNoProviderKeepsTheImageItChose(t *testing.T) {
	e := newEnv()
	got := decode(t, e.save(t, withSandbox(`{"provider":"none","room_image":"standard"}`)))
	if got.Sandbox.Provider != "none" || got.Sandbox.RoomImage != "standard" {
		t.Fatalf("sandbox = %+v, want none, keeping standard", got.Sandbox)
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

func setStoredSize(e *env, memory int32) {
	cpus, disk := int32(1), int32(1024)
	e.store.row.SandboxWorkspaceMemoryMb, e.store.row.SandboxWorkspaceCpus, e.store.row.SandboxWorkspaceDiskMb = &memory, &cpus, &disk
}

func TestABadRoomImageIsRefusedAndNothingIsSaved(t *testing.T) {
	for name, tc := range map[string]struct {
		stored func(*env)
		body   string
		says   string
	}{
		"not an image": {
			body: `{` + sbx + `,"room_image":"gpu"}`,
			says: "sandbox.room_image must be lite, standard or own",
		},
		"standard just under its floor": {
			body: `{` + sbx + `,"room_image":"standard","workspace_size":{"memory_mb":767,"cpus":1,"disk_mb":1024}}`,
			says: "at least 768 MB of memory; sandbox.workspace_size.memory_mb is 767",
		},
		"standard with an own e2b template": {
			body: `{"provider":"e2b","api_key":"k","template":"ours","room_image":"standard"}`,
			says: "own E2B template",
		},
		"an own e2b template given to a standard team": {
			stored: func(e *env) { e.store.row.SandboxRoomImage = "standard" },
			body:   `{"provider":"e2b","api_key":"k","template":"ours"}`,
			says:   "send room_image lite, or no template",
		},
		"a standard team's workspace made too small": {
			stored: func(e *env) { e.store.row.SandboxRoomImage = "standard" },
			body:   `{"provider":"sandboxd","url":"https://sbx.example","workspace_size":{"memory_mb":512,"cpus":1,"disk_mb":1024}}`,
			says:   "at least 768 MB",
		},
		"standard chosen for a workspace already too small": {
			stored: func(e *env) { setStoredSize(e, 512) },
			body:   `{"provider":"sandboxd","url":"https://sbx.example","room_image":"standard"}`,
			says:   "at least 768 MB",
		},
		"not an image, with no provider": {
			body: `{"provider":"none","room_image":"gpu"}`,
			says: "sandbox.room_image must be lite, standard or own",
		},
		"standard with no provider and a template": {
			body: `{"provider":"none","template":"ours","room_image":"standard"}`,
			says: "none takes none",
		},
		"a misspelt field": {
			body: `{` + sbx + `,"roomimage":"standard"}`,
			says: "invalid request body",
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv()
			id := uuid.New()
			e.storedSandbox("sandboxd", &id, ptr("https://sbx.example"))
			if tc.stored != nil {
				tc.stored(e)
			}
			rec := e.save(t, withSandbox(tc.body))
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), tc.says) {
				t.Fatalf("got %d %q, want 400 saying %q", rec.Code, rec.Body, tc.says)
			}
			if len(e.store.upserts) != 0 || len(e.secrets.puts) != 0 {
				t.Fatal("a refused save wrote something")
			}
		})
	}
}

// The floor is the image's: standard at exactly its minimum, standard with
// the provider's own size, and a standard team leaving its own template
// behind for lite, are all saved.
func TestWhatStandardFitsIsSaved(t *testing.T) {
	for name, tc := range map[string]struct {
		stored func(*env)
		body   string
		image  string
	}{
		"at 768 MB": {
			body:  `{` + sbx + `,"room_image":"standard","workspace_size":{"memory_mb":768,"cpus":1,"disk_mb":1024}}`,
			image: "standard",
		},
		"the provider's own size": {
			stored: func(e *env) { setStoredSize(e, 512) },
			body:   `{"provider":"sandboxd","url":"https://sbx.example","room_image":"standard","workspace_size":null}`,
			image:  "standard",
		},
		"an own template, back on lite": {
			stored: func(e *env) { e.store.row.SandboxRoomImage = "standard" },
			body:   `{"provider":"e2b","api_key":"k","template":"ours","room_image":"lite"}`,
			image:  "lite",
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv()
			id := uuid.New()
			e.storedSandbox("sandboxd", &id, ptr("https://sbx.example"))
			if tc.stored != nil {
				tc.stored(e)
			}
			if got := decode(t, e.save(t, withSandbox(tc.body))); got.Sandbox.RoomImage != tc.image {
				t.Fatalf("room_image = %q, want %q", got.Sandbox.RoomImage, tc.image)
			}
		})
	}
}

// Two saves that cross, one choosing standard and one shrinking the size,
// are refused by the table; the caller hears to read again and retry.
func TestASaveTheTableRefusesForACrossedImageIsAConflict(t *testing.T) {
	e := newEnv()
	e.store.upsertErr = &pgconn.PgError{Code: "23514", ConstraintName: "team_settings_sandbox_room_image_memory"}
	rec := e.save(t, withSandbox(`{`+sbx+`,"room_image":"standard"}`))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "room image or workspace size changed while saving") {
		t.Fatalf("got %d %q, want 409", rec.Code, rec.Body)
	}
}

// An E2B team's templates follow its image: standard's are asked for and
// read, and going back to lite asks for lite's.
func TestAnE2BTeamsTemplatesFollowItsImage(t *testing.T) {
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

	decode(t, e.save(t, withSandbox(`{"provider":"e2b","room_image":"lite"}`)))
	if len(tpl.wants) != 2 || tpl.wants[1].image != sandboxpkg.Lite {
		t.Fatalf("asked %+v, want lite's after going back", tpl.wants)
	}
}

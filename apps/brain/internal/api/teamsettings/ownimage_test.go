package teamsettings

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	sandboxpkg "github.com/LaplacianAI/openarity/apps/brain/internal/sandbox"
)

const ownRef = "ghcr.io/acme/room:1"

// storedOwn puts the stored team on its own image.
func storedOwn(e *env) {
	e.store.row.SandboxRoomImage = "own"
	e.store.row.SandboxOwnImage = ptr(ownRef)
}

func TestAnOwnImageIsSavedAndShown(t *testing.T) {
	e := newEnv()
	got := decode(t, e.save(t, withSandbox(`{`+sbx+`,"room_image":"own","own_image":"`+ownRef+`"}`)))
	if p := e.store.upserts[0]; p.SandboxOwnImage == nil || *p.SandboxOwnImage != ownRef {
		t.Fatalf("saved own image = %v, want %s", p.SandboxOwnImage, ownRef)
	}
	if got.Sandbox.RoomImage != "own" || got.Sandbox.OwnImage == nil || *got.Sandbox.OwnImage != ownRef {
		t.Fatalf("shown %q %v, want own %s", got.Sandbox.RoomImage, got.Sandbox.OwnImage, ownRef)
	}
}

// A save that leaves the own image out keeps it while the image stays own,
// whether it sends the sandbox or not; one that moves to lite or standard
// forgets it, as the table requires.
func TestTheOwnImageIsKeptOnlyWhileTheImageIsOwn(t *testing.T) {
	for name, tc := range map[string]struct {
		body  string
		image string
		own   *string
	}{
		"the sandbox sent without it":   {withSandbox(`{` + sbx + `}`), "own", ptr(ownRef)},
		"room_image own sent again":     {withSandbox(`{` + sbx + `,"room_image":"own"}`), "own", ptr(ownRef)},
		"a new reference":               {withSandbox(`{` + sbx + `,"room_image":"own","own_image":"ghcr.io/acme/room:2"}`), "own", ptr("ghcr.io/acme/room:2")},
		"a new reference alone":         {withSandbox(`{` + sbx + `,"own_image":"ghcr.io/acme/room:2"}`), "own", ptr("ghcr.io/acme/room:2")},
		"a save of something else":      {withSandbox(""), "own", ptr(ownRef)},
		"back to lite":                  {withSandbox(`{` + sbx + `,"room_image":"lite"}`), "lite", nil},
		"on to standard":                {withSandbox(`{` + sbx + `,"room_image":"standard"}`), "standard", nil},
		"no provider, still own":        {withSandbox(`{"provider":"none"}`), "own", ptr(ownRef)},
		"no provider, and back to lite": {withSandbox(`{"provider":"none","room_image":"lite"}`), "lite", nil},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv()
			id := uuid.New()
			e.storedSandbox("sandboxd", &id, ptr("https://sbx.example"))
			storedOwn(e)
			got := decode(t, e.save(t, tc.body))
			if got.Sandbox.RoomImage != tc.image {
				t.Fatalf("room_image = %q, want %q", got.Sandbox.RoomImage, tc.image)
			}
			switch saved := got.Sandbox.OwnImage; {
			case tc.own == nil && saved != nil:
				t.Fatalf("own_image = %q, want it forgotten", *saved)
			case tc.own != nil && (saved == nil || *saved != *tc.own):
				t.Fatalf("own_image = %v, want %q", saved, *tc.own)
			}
		})
	}
}

func TestABadOwnImageIsRefusedAndNothingIsSaved(t *testing.T) {
	for name, tc := range map[string]struct {
		stored func(*env)
		body   string
		says   string
	}{
		"own with no reference": {
			body: `{` + sbx + `,"room_image":"own"}`,
			says: "sandbox.own_image is required with room_image own",
		},
		"a reference with lite": {
			body: `{` + sbx + `,"room_image":"lite","own_image":"` + ownRef + `"}`,
			says: "sandbox.own_image is for room_image own; this save leaves the image lite",
		},
		"a reference with the stored standard": {
			stored: func(e *env) { e.store.row.SandboxRoomImage = "standard" },
			body:   `{` + sbx + `,"own_image":"` + ownRef + `"}`,
			says:   "this save leaves the image standard",
		},
		"own with an own e2b template": {
			body: `{"provider":"e2b","api_key":"k","template":"ours","room_image":"own","own_image":"` + ownRef + `"}`,
			says: "already its own image",
		},
		"an own e2b template given to an own team": {
			stored: storedOwn,
			body:   `{"provider":"e2b","api_key":"k","template":"ours"}`,
			says:   "already its own image",
		},
		"a scheme":             {body: `{` + sbx + `,"room_image":"own","own_image":"https://ghcr.io/acme/room:1"}`, says: "must be an image reference"},
		"daytona's prefix":     {body: `{` + sbx + `,"room_image":"own","own_image":"image:ghcr.io/acme/room"}`, says: "must be an image reference"},
		"upper case path":      {body: `{` + sbx + `,"room_image":"own","own_image":"ghcr.io/Acme/room:1"}`, says: "must be an image reference"},
		"a space":              {body: `{` + sbx + `,"room_image":"own","own_image":"ghcr.io/acme/room :1"}`, says: "must be an image reference"},
		"an option":            {body: `{` + sbx + `,"room_image":"own","own_image":"--privileged"}`, says: "must be an image reference"},
		"empty":                {body: `{` + sbx + `,"room_image":"own","own_image":""}`, says: "must be an image reference"},
		"a short digest":       {body: `{` + sbx + `,"room_image":"own","own_image":"acme/room@sha256:abc"}`, says: "must be an image reference"},
		"past 255 bytes":       {body: `{` + sbx + `,"room_image":"own","own_image":"ghcr.io/acme/` + strings.Repeat("a", 250) + `"}`, says: "at most 255 bytes"},
		"no provider, no ref":  {body: `{"provider":"none","room_image":"own"}`, says: "sandbox.own_image is required"},
		"no provider, bad ref": {body: `{"provider":"none","room_image":"own","own_image":"bad ref"}`, says: "must be an image reference"},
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

// What an image reference may be, beyond the plain registry/path:tag.
func TestAnOwnImageTakesTheReferencesDockerDoes(t *testing.T) {
	for _, ref := range []string{
		"room",
		"acme/room",
		"acme/room:v1.2_rc-3",
		"localhost:5000/room:1",
		"registry.example.com:443/team/sub/room:latest",
		"ghcr.io/acme/my__room-x.y:1",
		"acme/room@sha256:" + strings.Repeat("ab", 32),
		"acme/room:1@sha256:" + strings.Repeat("0f", 32),
	} {
		t.Run(ref, func(t *testing.T) {
			got := decode(t, newEnv().save(t, withSandbox(`{`+sbx+`,"room_image":"own","own_image":"`+ref+`"}`)))
			if got.Sandbox.OwnImage == nil || *got.Sandbox.OwnImage != ref {
				t.Fatalf("own_image = %v, want %q", got.Sandbox.OwnImage, ref)
			}
		})
	}
}

// Two saves that cross, one choosing own and one leaving it, are refused by
// the table; the caller hears to read again and retry.
func TestASaveTheTableRefusesForACrossedOwnImageIsAConflict(t *testing.T) {
	for _, constraint := range []string{"team_settings_sandbox_own_image", "team_settings_sandbox_own_image_no_template"} {
		e := newEnv()
		e.store.upsertErr = &pgconn.PgError{Code: "23514", ConstraintName: constraint}
		rec := e.save(t, withSandbox(`{`+sbx+`,"room_image":"own","own_image":"`+ownRef+`"}`))
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "own image changed while saving") {
			t.Fatalf("%s: got %d %q, want 409", constraint, rec.Code, rec.Body)
		}
	}
}

// An E2B team on its own image asks for a template built of the reference.
func TestAnE2BTeamsOwnImageIsAskedForAsATemplate(t *testing.T) {
	e := newEnv()
	tpl := &fakeTemplates{}
	e.templates = tpl
	decode(t, e.save(t, withSandbox(`{"provider":"e2b","api_key":"e2b-key","room_image":"own","own_image":"`+ownRef+`"}`)))
	if len(tpl.wants) != 1 || tpl.wants[0].image != sandboxpkg.Own || tpl.wants[0].own != ownRef {
		t.Fatalf("asked %+v, want the own image's template", tpl.wants)
	}
}

// A save sends no stale reference: one that leaves own_image out sends null,
// for the query to keep what the table holds when it runs, and only a move to
// lite or standard asks for it cleared. Otherwise a save made from an old read
// would put back a reference another save had replaced.
func TestASaveSendsOnlyTheReferenceItWasGiven(t *testing.T) {
	for name, tc := range map[string]struct {
		body  string
		sent  *string
		clear bool
	}{
		"the sandbox without it": {withSandbox(`{` + sbx + `}`), nil, false},
		"own again, without it":  {withSandbox(`{` + sbx + `,"room_image":"own"}`), nil, false},
		"no sandbox at all":      {withSandbox(""), nil, false},
		"a new reference":        {withSandbox(`{` + sbx + `,"room_image":"own","own_image":"ghcr.io/acme/room:2"}`), ptr("ghcr.io/acme/room:2"), false},
		"to lite":                {withSandbox(`{` + sbx + `,"room_image":"lite"}`), nil, true},
		"to standard":            {withSandbox(`{` + sbx + `,"room_image":"standard"}`), nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv()
			id := uuid.New()
			e.storedSandbox("sandboxd", &id, ptr("https://sbx.example"))
			storedOwn(e)
			decode(t, e.save(t, tc.body))
			p := e.store.upserts[0]
			if (p.SandboxOwnImage == nil) != (tc.sent == nil) || (p.SandboxOwnImage != nil && *p.SandboxOwnImage != *tc.sent) {
				t.Errorf("sent own_image %v, want %v", p.SandboxOwnImage, tc.sent)
			}
			if p.ClearOwnImage != tc.clear {
				t.Errorf("clear = %v, want %v", p.ClearOwnImage, tc.clear)
			}
		})
	}
}

// 255 bytes is the most taken, as the table's CHECK has it.
func TestAnOwnImageOfExactly255BytesIsSaved(t *testing.T) {
	ref := "ghcr.io/acme/" + strings.Repeat("a", 255-len("ghcr.io/acme/"))
	got := decode(t, newEnv().save(t, withSandbox(`{`+sbx+`,"room_image":"own","own_image":"`+ref+`"}`)))
	if got.Sandbox.OwnImage == nil || len(*got.Sandbox.OwnImage) != 255 {
		t.Fatalf("own_image = %v, want the 255-byte reference", got.Sandbox.OwnImage)
	}
}

// A reference sent alone by a team that never saved is refused: there is no
// stored own image for it to be the reference of.
func TestAReferenceAloneOnAFirstSaveIsRefused(t *testing.T) {
	e := newEnv()
	rec := e.save(t, withSandbox(`{`+sbx+`,"own_image":"`+ownRef+`"}`))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "this save leaves the image lite") {
		t.Fatalf("got %d %q, want 400", rec.Code, rec.Body)
	}
	if len(e.store.upserts) != 0 {
		t.Fatal("a refused save wrote something")
	}
}

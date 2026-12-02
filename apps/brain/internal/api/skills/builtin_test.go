package skills

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/harness"
	"github.com/LaplacianAI/openarity/apps/brain/internal/skill/builtin"
	"github.com/LaplacianAI/openarity/apps/brain/internal/skill/hub"
)

func builtinPath(teamID uuid.UUID) string { return collection(teamID) + "/builtin" }

func shipped(t *testing.T, name string) builtin.Skill {
	t.Helper()
	s, ok := builtin.Find(name)
	if !ok {
		t.Fatalf("the brain ships no %s skill", name)
	}
	return s
}

// The catalog is what the brain ships, each with the source that adds it.
func TestTheBuiltinCatalogListsWhatTheBrainShips(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	rec := call(t, newRouteStore(), nil, &fakeAuthz{}, memberOf(teamID), http.MethodGet, builtinPath(teamID), nothing)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	var got struct {
		Skills []json.RawMessage `json:"skills"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got.Skills) != len(builtin.All()) {
		t.Fatalf("got %d skills, want %d: %v (%s)", len(got.Skills), len(builtin.All()), err, rec.Body)
	}
	for _, raw := range got.Skills {
		wantKeys(t, "builtin", keysOf(t, raw), "name", "source", "description", "compatibility", "license", "sha")
	}

	var first builtinSkill
	if err := json.Unmarshal(got.Skills[0], &first); err != nil {
		t.Fatal(err)
	}
	want := builtin.All()[0]
	if first.Source != builtin.Prefix+want.Name || first.SHA != want.SHA || first.Compatibility == "" {
		t.Errorf("first = %+v, want %s at %s", first, want.Source(), want.SHA)
	}
}

// The catalog is the team's to read: an outsider learns nothing, not even that
// the team exists.
func TestTheBuiltinCatalogIsForMembers(t *testing.T) {
	t.Parallel()

	rec := call(t, newRouteStore(), nil, &fakeAuthz{}, outsider(), http.MethodGet, builtinPath(uuid.New()), nothing)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

// Importing builtin:<name> through the real hub stores the shipped skill with
// its origin, and it is up to date.
func TestImportingABuiltinSkillStoresTheShippedVersion(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	s := newRouteStore()
	b := newBucket(s.txStore)
	pdf := shipped(t, "pdf")

	rec := callWith(t, s, b, hub.Hub{}, &fakeAuthz{allowed: true}, memberOf(teamID), http.MethodPost, importPath(teamID),
		importBody(t, "builtin:pdf"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	got := decodeDetail(t, rec)
	if got.Source != "builtin" || got.SourceRef == nil || *got.SourceRef != "builtin:pdf" ||
		got.SourceSHA == nil || *got.SourceSHA != pdf.SHA || got.UpdateAvailable {
		t.Errorf("imported = %+v", got.summary)
	}
	if got.Compatibility == nil || *got.Compatibility != pdf.Compatibility || len(got.Files) != len(pdf.Entries)-1 {
		t.Errorf("compatibility %v, %d files; want %q and %d", got.Compatibility, len(got.Files), pdf.Compatibility, len(pdf.Entries)-1)
	}
}

// A built-in skill added from an older brain says an update is waiting, in the
// skill and in the list, and a sync applies it.
func TestAnOlderBuiltinSkillHasAnUpdateThatSyncApplies(t *testing.T) {
	t.Parallel()

	pdf := shipped(t, "pdf")
	s, b, row := seeded(t, harness.SkillOrigin{Source: "builtin", Ref: text("builtin:pdf"), SHA: text(oldSHA)})
	u := memberOf(row.TeamID)

	if got := decodeDetail(t, call(t, s, b, &fakeAuthz{}, u, http.MethodGet, one(row.TeamID, row.ID), nothing)); !got.UpdateAvailable {
		t.Error("get: update_available = false for a skill from an older brain")
	}
	var page struct {
		Items []listed `json:"items"`
	}
	rec := call(t, s, b, &fakeAuthz{}, u, http.MethodGet, collection(row.TeamID), nothing)
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || len(page.Items) != 1 || !page.Items[0].UpdateAvailable {
		t.Errorf("list: %v %s; want the row to show its update", err, rec.Body)
	}

	rec = callWith(t, s, b, hub.Hub{}, &fakeAuthz{allowed: true}, u, http.MethodPost, syncPath(row.TeamID, row.ID), nothing)
	if rec.Code != http.StatusOK {
		t.Fatalf("sync status = %d (%s)", rec.Code, rec.Body)
	}
	got := decodeDetail(t, rec)
	if got.SourceSHA == nil || *got.SourceSHA != pdf.SHA || got.UpdateAvailable {
		t.Errorf("after sync = %+v, sha %v; want the shipped %s and no update", got.summary, got.SourceSHA, pdf.SHA)
	}
}

// Only a built-in skill is checked: a GitHub import at any commit, or a
// built-in the brain no longer ships, has no update to offer.
func TestOnlyAShippedBuiltinCanHaveAnUpdate(t *testing.T) {
	t.Parallel()

	cases := map[string]harness.SkillOrigin{
		"github":          {Source: "github", Ref: text("builtin:pdf"), SHA: text(oldSHA)},
		"no longer built": {Source: "builtin", Ref: text("builtin:gone"), SHA: text(oldSHA)},
		"current":         {Source: "builtin", Ref: text("builtin:pdf"), SHA: text(shipped(t, "pdf").SHA)},
	}
	for name, o := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if updateAvailable(o.Source, o.Ref, o.SHA) {
				t.Errorf("updateAvailable(%s, %s, %s) = true", o.Source, *o.Ref, *o.SHA)
			}
		})
	}
	if updateAvailable("upload", nil, nil) {
		t.Error("an upload has an update")
	}
}

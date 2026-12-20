package store

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/secrets"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

func searchKeyPath(team, id uuid.UUID) string {
	return secrets.Path(team, secrets.KindSearch, id)
}

// settings is a valid row with search off; each test changes what it is about.
func settings(team uuid.UUID) db.UpsertTeamSettingsParams {
	return db.UpsertTeamSettingsParams{
		SandboxProvider: "none", BrowserProvider: "none",
		TeamID:              team,
		SearchProvider:      "none",
		CompactionMessages:  100,
		CompactionTokensMin: 50_000, CompactionTokensMax: 60_000,
	}
}

func keyed(team uuid.UUID, provider string, id uuid.UUID) db.UpsertTeamSettingsParams {
	p := settings(team)
	p.SearchProvider = provider
	p.SearchSecretID = &id
	return p
}

func mustUpsertSettings(t *testing.T, q interface {
	UpsertTeamSettings(ctx context.Context, arg db.UpsertTeamSettingsParams) (db.TeamSetting, error)
}, arg db.UpsertTeamSettingsParams,
) db.TeamSetting {
	t.Helper()

	row, err := q.UpsertTeamSettings(t.Context(), arg)
	if err != nil {
		t.Fatalf("UpsertTeamSettings: %v", err)
	}
	return row
}

func secretPaths(t *testing.T, s *Store) []string {
	t.Helper()

	var paths []string
	for _, row := range secretTombstones(t, s) {
		paths = append(paths, row.Path)
	}
	sort.Strings(paths)
	return paths
}

func samePaths(got, want []string) bool {
	sort.Strings(want)
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// No row until the first save, so creating a team writes nothing here and
// teams that existed before this table need no backfill. The API reads the
// absence as the defaults.
// A new team asks before its agents write, and has every other setting at
// its default. A team from before approvals, made by a bare insert as the
// old code made them, has no row until it saves, and reads off.
func TestANewTeamStartsAskingBeforeWrites(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "fresh")

	got, err := s.GetTeamSettings(t.Context(), team.ID)
	if err != nil {
		t.Fatalf("GetTeamSettings on a new team: %v", err)
	}
	if got.ApprovalMode != "writes" || got.ApprovalTtlMinutes != 60 || got.SearchProvider != "none" ||
		got.Improvement || got.CompactionMessages != 100 || got.ModelName != nil {
		t.Errorf("a new team's settings = %+v; want writes for 60 minutes and every other default", got)
	}

	old := bareTeam(t, s, "from-before")
	if _, err := s.GetTeamSettings(t.Context(), old); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("GetTeamSettings on a team from before approvals: %v, want pgx.ErrNoRows", err)
	}
}

// A taken name refuses the team and leaves no settings behind.
func TestATakenTeamNameMakesNoSettings(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	mustCreate(t, s, "taken")
	before := countRows(t, s, "team_settings")
	if _, err := s.CreateTeam(t.Context(), "taken"); err == nil {
		t.Fatal("a second team took the same name")
	}
	if after := countRows(t, s, "team_settings"); after != before {
		t.Errorf("team_settings went from %d to %d rows for a refused team", before, after)
	}
}

func TestTheColumnDefaultsAreTheSpecsDefaults(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := bareTeam(t, s, "defaults")

	if _, err := s.pool.Exec(t.Context(),
		`INSERT INTO team_settings (team_id) VALUES ($1)`, team); err != nil {
		t.Fatalf("inserting a bare row: %v", err)
	}
	got, err := s.GetTeamSettings(t.Context(), team)
	if err != nil {
		t.Fatalf("GetTeamSettings: %v", err)
	}

	if got.CompactionTokensMin != 50_000 || got.CompactionTokensMax != 60_000 {
		t.Errorf("token defaults = %d to %d, want 50,000 to 60,000, the spec's",
			got.CompactionTokensMin, got.CompactionTokensMax)
	}
	if got.SearchProvider != "none" || got.Improvement || got.CompactionMessages != 100 ||
		got.ModelName != nil || got.SearchSecretID != nil || got.ApprovalMode != "off" {
		t.Errorf("defaults = provider %q, learning %v, compaction %d, model %v, secret %v, approvals %q; "+
			"want none, false, 100, nil, nil, off",
			got.SearchProvider, got.Improvement, got.CompactionMessages, got.ModelName, got.SearchSecretID, got.ApprovalMode)
	}
}

// bareTeam is a team made without its settings, as teams were before
// approvals.
func bareTeam(t *testing.T, s *Store, name string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := s.pool.QueryRow(t.Context(), `INSERT INTO teams (name) VALUES ($1) RETURNING id`, name).Scan(&id); err != nil {
		t.Fatalf("insert team: %v", err)
	}
	return id
}

func countRows(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	if err := s.pool.QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestUpsertingTwiceKeepsOneRow(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "twice")

	mustUpsertSettings(t, s, settings(team.ID))
	// The first save is put a day in the past, so the second's moving it
	// forward does not hang on two readings of now() a moment apart, which a
	// runner's clock stepping back, or one microsecond holding both, defeats.
	past := time.Now().Add(-24 * time.Hour)
	if _, err := s.pool.Exec(t.Context(), `UPDATE team_settings SET updated_at = $1 WHERE team_id = $2`, past, team.ID); err != nil {
		t.Fatalf("backdating: %v", err)
	}

	again := settings(team.ID)
	again.Improvement = true
	second := mustUpsertSettings(t, s, again)

	if !second.Improvement {
		t.Error("the second save did not change learning")
	}
	if !second.UpdatedAt.After(past.Add(time.Hour)) {
		t.Errorf("updated_at %v stayed where the first save left it, %v", second.UpdatedAt, past)
	}

	var n int
	if err := s.pool.QueryRow(t.Context(),
		`SELECT count(*) FROM team_settings WHERE team_id = $1`, team.ID).Scan(&n); err != nil {
		t.Fatalf("counting: %v", err)
	}
	if n != 1 {
		t.Errorf("%d rows for one team, want 1", n)
	}
}

// A team starts on lite; a save that names an image sets it, and one that
// names none keeps what is stored, so a client that predates the image
// cannot reset a team to lite.
func TestTheRoomImageIsLiteUntilChosenAndKeptWhenLeftOut(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "images")

	if got := mustUpsertSettings(t, s, settings(team.ID)).SandboxRoomImage; got != "lite" {
		t.Fatalf("first save = %q, want lite", got)
	}
	standard := "standard"
	chosen := settings(team.ID)
	chosen.SandboxRoomImage = &standard
	if got := mustUpsertSettings(t, s, chosen).SandboxRoomImage; got != "standard" {
		t.Fatalf("choosing = %q, want standard", got)
	}
	if got := mustUpsertSettings(t, s, settings(team.ID)).SandboxRoomImage; got != "standard" {
		t.Fatalf("a save naming none = %q, want the stored standard", got)
	}
}

// The table holds standard to its floor only where a size is set: at the
// floor, on the provider's own size, and lite under it are all kept.
func TestTheTableKeepsWhatStandardFits(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	for name, tc := range map[string]struct {
		image  string
		memory *int32
	}{
		"standard at 768":          {image: "standard", memory: ptrInt32(768)},
		"standard, provider's own": {image: "standard"},
		"lite at 512":              {image: "lite", memory: ptrInt32(512)},
	} {
		t.Run(name, func(t *testing.T) {
			p := settings(mustCreate(t, s, "fits-"+strings.ReplaceAll(name, " ", "-")).ID)
			image := tc.image
			p.SandboxRoomImage = &image
			if tc.memory != nil {
				cpus, disk := int32(1), int32(1024)
				p.SandboxWorkspaceMemoryMb, p.SandboxWorkspaceCpus, p.SandboxWorkspaceDiskMb = tc.memory, &cpus, &disk
			}
			if got := mustUpsertSettings(t, s, p).SandboxRoomImage; got != tc.image {
				t.Fatalf("room image = %q, want %q", got, tc.image)
			}
		})
	}
}

func ptrInt32(n int32) *int32 { return &n }

// An E2B template is of one of the two images, as the table holds it.
func TestAnE2BTemplateIsOfAnImageThereIs(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "templates")
	reason := "refused"
	_, err := s.SaveE2BTemplate(t.Context(), db.SaveE2BTemplateParams{
		TeamID: team.ID, SandboxSecretID: uuid.New(), Name: "openarity-sandbox-gpu-abc", RoomImage: "gpu",
		Status: "failed", Error: &reason,
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.ConstraintName != "e2b_templates_room_image" {
		t.Fatalf("SaveE2BTemplate = %v, want e2b_templates_room_image to refuse it", err)
	}
}

// The API validates all of this first. The database refuses it as well, so a
// row written by anything else — a migration, psql, a future handler — cannot
// hold a state the brain would then have to interpret.
func TestTeamSettingsRefuseWhatTheAPIWould(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "refused")

	name := "gpt-5"
	url := "http://searxng:8080"
	var (
		zero  int32 = 0
		some  int32 = 1024
		hot         = 2.5
		chill       = -0.1
	)

	for label, tc := range map[string]struct {
		edit       func(p *db.UpsertTeamSettingsParams)
		constraint string
	}{
		"a model name with no max_tokens": {
			func(p *db.UpsertTeamSettingsParams) { p.ModelName = &name },
			"team_settings_model_complete",
		},
		"max_tokens with no model name": {
			func(p *db.UpsertTeamSettingsParams) { p.ModelMaxTokens = &some },
			"team_settings_model_complete",
		},
		"max_tokens of zero": {
			func(p *db.UpsertTeamSettingsParams) { p.ModelName, p.ModelMaxTokens = &name, &zero },
			"team_settings_model_max_tokens_positive",
		},
		"a temperature above 2": {
			func(p *db.UpsertTeamSettingsParams) {
				p.ModelName, p.ModelMaxTokens, p.ModelTemperature = &name, &some, &hot
			},
			"team_settings_model_temperature_range",
		},
		"a temperature below 0": {
			func(p *db.UpsertTeamSettingsParams) {
				p.ModelName, p.ModelMaxTokens, p.ModelTemperature = &name, &some, &chill
			},
			"team_settings_model_temperature_range",
		},
		"a provider nobody wrote": {
			func(p *db.UpsertTeamSettingsParams) { p.SearchProvider = "bing" },
			"team_settings_search_provider_known",
		},
		"searxng with no url": {
			func(p *db.UpsertTeamSettingsParams) { p.SearchProvider = "searxng" },
			"team_settings_search_url_iff_self_hosted",
		},
		"self-hosted firecrawl with no url": {
			func(p *db.UpsertTeamSettingsParams) { p.SearchProvider = "firecrawl-oss" },
			"team_settings_search_url_iff_self_hosted",
		},
		"a url with search off": {
			func(p *db.UpsertTeamSettingsParams) { p.SearchUrl = &url },
			"team_settings_search_url_iff_self_hosted",
		},
		"firecrawl cloud with a url": {
			func(p *db.UpsertTeamSettingsParams) {
				id := uuid.New()
				p.SearchProvider, p.SearchUrl, p.SearchSecretID = "firecrawl-cloud", &url, &id
			},
			"team_settings_search_url_iff_self_hosted",
		},
		"brave with no key": {
			func(p *db.UpsertTeamSettingsParams) { p.SearchProvider = "brave" },
			"team_settings_search_secret_required",
		},
		"firecrawl cloud with no key": {
			func(p *db.UpsertTeamSettingsParams) { p.SearchProvider = "firecrawl-cloud" },
			"team_settings_search_secret_required",
		},
		"a key with search off": {
			func(p *db.UpsertTeamSettingsParams) { id := uuid.New(); p.SearchSecretID = &id },
			"team_settings_search_secret_allowed",
		},
		"searxng with a key": {
			func(p *db.UpsertTeamSettingsParams) {
				id := uuid.New()
				p.SearchProvider, p.SearchUrl, p.SearchSecretID = "searxng", &url, &id
			},
			"team_settings_search_secret_allowed",
		},
		"compaction below 10": {
			func(p *db.UpsertTeamSettingsParams) { p.CompactionMessages = 9 },
			"team_settings_compaction_range",
		},
		"compaction above 10000": {
			func(p *db.UpsertTeamSettingsParams) { p.CompactionMessages = 10001 },
			"team_settings_compaction_range",
		},
		"least tokens below 30,000": {
			func(p *db.UpsertTeamSettingsParams) { p.CompactionTokensMin = 29_999 },
			"team_settings_compaction_tokens_min_range",
		},
		"most tokens above 1,000,000": {
			func(p *db.UpsertTeamSettingsParams) { p.CompactionTokensMax = 1_000_001 },
			"team_settings_compaction_tokens_max_range",
		},
		"least tokens above most": {
			func(p *db.UpsertTeamSettingsParams) { p.CompactionTokensMin, p.CompactionTokensMax = 70_000, 60_000 },
			"team_settings_compaction_tokens_order",
		},
		"a room image there is not": {
			func(p *db.UpsertTeamSettingsParams) { gpu := "gpu"; p.SandboxRoomImage = &gpu },
			"team_settings_sandbox_room_image",
		},
		"standard on a workspace under its floor": {
			func(p *db.UpsertTeamSettingsParams) {
				standard, memory, cpus, disk := "standard", int32(767), int32(1), int32(1024)
				p.SandboxRoomImage = &standard
				p.SandboxWorkspaceMemoryMb, p.SandboxWorkspaceCpus, p.SandboxWorkspaceDiskMb = &memory, &cpus, &disk
			},
			"team_settings_sandbox_room_image_memory",
		},
		"own with no reference": {
			func(p *db.UpsertTeamSettingsParams) { own := "own"; p.SandboxRoomImage = &own },
			"team_settings_sandbox_own_image",
		},
		"a reference with lite": {
			func(p *db.UpsertTeamSettingsParams) { ref := "ghcr.io/acme/room:1"; p.SandboxOwnImage = &ref },
			"team_settings_sandbox_own_image",
		},
		"an empty reference": {
			func(p *db.UpsertTeamSettingsParams) {
				own, ref := "own", ""
				p.SandboxRoomImage, p.SandboxOwnImage = &own, &ref
			},
			"team_settings_sandbox_own_image_length",
		},
		"a reference past 255 bytes": {
			func(p *db.UpsertTeamSettingsParams) {
				own, ref := "own", strings.Repeat("a", 256)
				p.SandboxRoomImage, p.SandboxOwnImage = &own, &ref
			},
			"team_settings_sandbox_own_image_length",
		},
		"own beside an own e2b template": {
			func(p *db.UpsertTeamSettingsParams) {
				own, ref, e2b, tpl, key := "own", "ghcr.io/acme/room:1", "e2b", "ours", uuid.New()
				p.SandboxRoomImage, p.SandboxOwnImage = &own, &ref
				p.SandboxProvider, p.SandboxTemplate, p.SandboxSecretID = e2b, &tpl, &key
			},
			"team_settings_sandbox_own_image_no_template",
		},
	} {
		t.Run(label, func(t *testing.T) {
			p := settings(team.ID)
			tc.edit(&p)

			_, err := s.UpsertTeamSettings(t.Context(), p)

			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
				t.Fatalf("UpsertTeamSettings = %v, want a check violation (23514)", err)
			}
			if pgErr.ConstraintName != tc.constraint {
				t.Errorf("refused by %q, want %q", pgErr.ConstraintName, tc.constraint)
			}
		})
	}
}

// Self-hosted Firecrawl is the one provider whose key is optional: an
// instance may run with authentication off.
func TestSelfHostedFirecrawlTakesAKeyOrNone(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	url := "https://firecrawl.internal.example"

	for name, id := range map[string]*uuid.UUID{"with a key": ptrTo(uuid.New()), "without": nil} {
		t.Run(name, func(t *testing.T) {
			team := mustCreate(t, s, "oss-"+name)
			p := settings(team.ID)
			p.SearchProvider, p.SearchUrl, p.SearchSecretID = "firecrawl-oss", &url, id
			mustUpsertSettings(t, s, p)
		})
	}
}

func ptrTo[T any](v T) *T { return &v }

// Every key is written to a path of its own, and a trigger records the one it
// replaces. One fixed path would let the tombstone of a cleared key destroy a
// key saved after it but before the sweep ran.
func TestReplacingTheSearchKeyTombstonesTheOldOne(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "replaced")
	a, b := uuid.New(), uuid.New()

	mustUpsertSettings(t, s, keyed(team.ID, "brave", a))
	mustUpsertSettings(t, s, keyed(team.ID, "tavily", b))

	if got, want := secretPaths(t, s), []string{searchKeyPath(team.ID, a)}; !samePaths(got, want) {
		t.Errorf("tombstones = %v, want %v", got, want)
	}
}

// The commonest save: something else changed and the key did not. Nothing may
// be destroyed, or every learning switch flipped in the dashboard would take
// search down with it.
func TestKeepingTheSearchKeyTombstonesNothing(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "kept")
	a := uuid.New()

	mustUpsertSettings(t, s, keyed(team.ID, "brave", a))
	again := keyed(team.ID, "brave", a)
	again.Improvement = true
	mustUpsertSettings(t, s, again)

	if got := secretPaths(t, s); len(got) != 0 {
		t.Errorf("tombstones = %v, want none", got)
	}
}

func TestTurningSearchOffTombstonesTheKey(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "off")
	a := uuid.New()

	mustUpsertSettings(t, s, keyed(team.ID, "brave", a))
	mustUpsertSettings(t, s, settings(team.ID))

	if got, want := secretPaths(t, s), []string{searchKeyPath(team.ID, a)}; !samePaths(got, want) {
		t.Errorf("tombstones = %v, want %v", got, want)
	}
}

// A cascade runs no Go, so only a trigger on team_settings itself sees the
// row go when its team is deleted.
func TestDeletingATeamTombstonesItsSearchKey(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "gone")
	a := uuid.New()
	mustUpsertSettings(t, s, keyed(team.ID, "tavily", a))

	if _, err := s.pool.Exec(t.Context(), `DELETE FROM teams WHERE id = $1`, team.ID); err != nil {
		t.Fatalf("deleting the team: %v", err)
	}

	rows := secretTombstones(t, s)
	for _, row := range rows {
		if row.Path == searchKeyPath(team.ID, a) {
			if row.TeamID != team.ID {
				t.Errorf("recorded team %s, want %s", row.TeamID, team.ID)
			}
			return
		}
	}
	t.Errorf("no tombstone at %q: %v", searchKeyPath(team.ID, a), rows)
}

func TestDeletingSettingsWithNoKeyTombstonesNothing(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "keyless")
	mustUpsertSettings(t, s, settings(team.ID))

	if _, err := s.pool.Exec(t.Context(), `DELETE FROM teams WHERE id = $1`, team.ID); err != nil {
		t.Fatalf("deleting the team: %v", err)
	}
	// The team's attachment key is tombstoned by the teams trigger; only a
	// search path would be this table's.
	for _, path := range secretPaths(t, s) {
		if strings.Contains(path, "/search/") {
			t.Errorf("tombstoned %q: a null id is not a path", path)
		}
	}
}

// Two saves at once: each wrote its key to its own path before saving, so
// whichever loses the row must have its path recorded, along with the key the
// winner replaced. The current key is never recorded.
func TestTwoSavesRacingTombstoneEveryKeyButTheOneKept(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "racing")
	x, a, b := uuid.New(), uuid.New(), uuid.New()
	mustUpsertSettings(t, s, keyed(team.ID, "brave", x))

	first, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	defer func() { _ = first.Rollback(t.Context()) }()
	mustUpsertSettings(t, db.New(first), keyed(team.ID, "brave", a))

	done := make(chan error, 1)
	go func() {
		_, err := s.UpsertTeamSettings(t.Context(), keyed(team.ID, "brave", b))
		done <- err
	}()

	// The second save has to be waiting on the first's row lock before the
	// first commits, or this is two saves in a row rather than a race.
	deadline := time.Now().Add(5 * time.Second)
	for {
		var waiting bool
		if err := s.pool.QueryRow(t.Context(),
			`SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			  WHERE wait_event_type = 'Lock' AND query LIKE '%team_settings%')`).Scan(&waiting); err != nil {
			t.Fatalf("watching for the lock wait: %v", err)
		}
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the second save never waited on the first")
		}
		time.Sleep(10 * time.Millisecond)
	}

	if err := first.Commit(t.Context()); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the second save: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the second save never finished")
	}

	got, err := s.GetTeamSettings(t.Context(), team.ID)
	if err != nil {
		t.Fatalf("GetTeamSettings: %v", err)
	}
	if got.SearchSecretID == nil || *got.SearchSecretID != b {
		t.Fatalf("kept %v, want the last save's key %s", got.SearchSecretID, b)
	}
	want := []string{searchKeyPath(team.ID, x), searchKeyPath(team.ID, a)}
	if paths := secretPaths(t, s); !samePaths(paths, want) {
		t.Errorf("tombstones = %v, want %v", paths, want)
	}
}

// The handler's path when a save fails after its key reached the secret
// store: record that key so the sweep removes it, rather than leaving a
// credential nothing names.
func TestRecordingADeletedSecretIsIdempotent(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "orphan")
	path := searchKeyPath(team.ID, uuid.New())

	for range 2 {
		if err := s.RecordDeletedSecret(t.Context(), db.RecordDeletedSecretParams{
			Path: path, TeamID: team.ID,
		}); err != nil {
			t.Fatalf("RecordDeletedSecret: %v", err)
		}
	}
	if got := secretPaths(t, s); !samePaths(got, []string{path}) {
		t.Errorf("tombstones = %v, want one at %q", got, path)
	}
}

// A team on its own image keeps the reference, and an E2B team's template
// built of it is kept as any other.
func TestAnOwnImageAndItsTemplateAreKept(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "own")
	p := settings(team.ID)
	own, ref := "own", "ghcr.io/acme/room:1"
	p.SandboxRoomImage, p.SandboxOwnImage = &own, &ref
	if got := mustUpsertSettings(t, s, p); got.SandboxRoomImage != "own" || got.SandboxOwnImage == nil || *got.SandboxOwnImage != ref {
		t.Fatalf("saved %q %v, want own %s", got.SandboxRoomImage, got.SandboxOwnImage, ref)
	}
	if _, err := s.SaveE2BTemplate(t.Context(), db.SaveE2BTemplateParams{
		TeamID: team.ID, SandboxSecretID: uuid.New(), Name: "openarity-sandbox-own-f747beaa6f33", RoomImage: "own",
		Status: "building", TemplateID: ptrTo("tpl"), BuildID: ptrTo("b1"),
	}); err != nil {
		t.Fatalf("SaveE2BTemplate of an own image: %v", err)
	}
}

// A save that leaves the reference out keeps the one the table holds when it
// runs, not one the caller read before: another save's new reference stays.
// Only a save that clears it, moving to another image, forgets it.
func TestASaveThatLeavesTheOwnImageOutKeepsTheNewestOne(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "own-race")
	own, first, second, lite := "own", "ghcr.io/acme/room:1", "ghcr.io/acme/room:2", "lite"

	p := settings(team.ID)
	p.SandboxRoomImage, p.SandboxOwnImage = &own, &first
	mustUpsertSettings(t, s, p)
	p.SandboxOwnImage = &second
	mustUpsertSettings(t, s, p)

	stale := settings(team.ID)
	if got := mustUpsertSettings(t, s, stale); got.SandboxRoomImage != "own" || got.SandboxOwnImage == nil || *got.SandboxOwnImage != second {
		t.Fatalf("after a save that left it out: %q %v, want own %s", got.SandboxRoomImage, got.SandboxOwnImage, second)
	}

	back := settings(team.ID)
	back.SandboxRoomImage, back.ClearOwnImage = &lite, true
	if got := mustUpsertSettings(t, s, back); got.SandboxRoomImage != "lite" || got.SandboxOwnImage != nil {
		t.Fatalf("after moving to lite: %q %v, want lite and no reference", got.SandboxRoomImage, got.SandboxOwnImage)
	}
}

// Postgres checks the upsert's INSERT row against the image's pairing before
// ON CONFLICT updates, even when a row is there. The INSERT row pairs on its
// own, so a save that sends a reference alone, or own alone, is for the
// stored row; and the row the update leaves is still checked, so a reference
// sent for a team no longer on own is refused.
func TestASaveForTheStoredOwnImageNeedsNotSendBoth(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := mustCreate(t, s, "own-insert-row")
	own, lite, first, second := "own", "lite", "ghcr.io/acme/room:1", "ghcr.io/acme/room:2"

	p := settings(team.ID)
	p.SandboxRoomImage, p.SandboxOwnImage = &own, &first
	mustUpsertSettings(t, s, p)

	alone := settings(team.ID)
	alone.SandboxOwnImage = &second
	if got := mustUpsertSettings(t, s, alone); got.SandboxRoomImage != "own" || *got.SandboxOwnImage != second {
		t.Fatalf("a reference alone: %q %v, want own %s", got.SandboxRoomImage, got.SandboxOwnImage, second)
	}

	again := settings(team.ID)
	again.SandboxRoomImage = &own
	if got := mustUpsertSettings(t, s, again); got.SandboxRoomImage != "own" || *got.SandboxOwnImage != second {
		t.Fatalf("own alone: %q %v, want own %s kept", got.SandboxRoomImage, got.SandboxOwnImage, second)
	}

	back := settings(team.ID)
	back.SandboxRoomImage, back.ClearOwnImage = &lite, true
	mustUpsertSettings(t, s, back)
	stale := settings(team.ID)
	stale.SandboxOwnImage = &first
	_, err := s.UpsertTeamSettings(t.Context(), stale)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.ConstraintName != "team_settings_sandbox_own_image" {
		t.Fatalf("a reference for a team now on lite = %v, want team_settings_sandbox_own_image to refuse it", err)
	}
}

// A save that pairs badly is refused by the table for a team that has a
// settings row, as every team made since StartTeamSettings has: the upsert
// updates it, and the row it leaves is checked. Only a team with no row at
// all gets the INSERT row, which pairs on its own and is lite with no
// reference. The API refuses both first (checkOwnImage).
func TestASaveThatPairsBadlyIsRefusedOrLite(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	own, ref := "own", "ghcr.io/acme/room:1"
	for name, edit := range map[string]func(p *db.UpsertTeamSettingsParams){
		"own with no reference": func(p *db.UpsertTeamSettingsParams) { p.SandboxRoomImage = &own },
		"a reference with lite": func(p *db.UpsertTeamSettingsParams) { p.SandboxOwnImage = &ref },
	} {
		t.Run(name, func(t *testing.T) {
			team := mustCreate(t, s, "pair-"+name)
			p := settings(team.ID)
			edit(&p)
			_, err := s.UpsertTeamSettings(t.Context(), p)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.ConstraintName != "team_settings_sandbox_own_image" {
				t.Fatalf("with a settings row: %v, want team_settings_sandbox_own_image to refuse it", err)
			}

			if _, err := s.Pool().Exec(t.Context(), `DELETE FROM team_settings WHERE team_id = $1`, team.ID); err != nil {
				t.Fatal(err)
			}
			if got := mustUpsertSettings(t, s, p); got.SandboxRoomImage != "lite" || got.SandboxOwnImage != nil {
				t.Fatalf("with no row: saved %q %v, want lite and no reference", got.SandboxRoomImage, got.SandboxOwnImage)
			}
		})
	}
}

// A first save that leaves the hand-over limit out takes the default, which
// the range check holds a row to: the query's literal is the Go constant.
func TestAFirstSaveTakesTheDefaultHandoverLimit(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	team := bareTeam(t, s, "handover-default")
	got := mustUpsertSettings(t, s, settings(team))
	if !got.Handovers || got.MaxHandovers != db.DefaultMaxHandovers {
		t.Errorf("a first save's hand-overs = %v, %d; want on, %d", got.Handovers, got.MaxHandovers, db.DefaultMaxHandovers)
	}
	eight := int32(8)
	p := settings(team)
	p.MaxHandovers = &eight
	if got = mustUpsertSettings(t, s, p); got.MaxHandovers != 8 {
		t.Errorf("a save of 8 kept %d", got.MaxHandovers)
	}
	if got = mustUpsertSettings(t, s, settings(team)); got.MaxHandovers != 8 {
		t.Errorf("a save that left it out made it %d, want 8 kept", got.MaxHandovers)
	}
}

// The chat's stop line names the stopper, or someone in the team, and each
// count in its own form.
func TestTheStopLineSaysWhatWasDone(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		who     string
		asked   int
		refused int64
		want    string
	}{
		{"", 0, 0, "Stopped by someone in the team: nothing was left at work; nothing more will be handed over."},
		{"Priya", 1, 0, "Stopped by Priya: 1 run in this chain was asked to stop; nothing more will be handed over."},
		{"Priya", 0, 1, "Stopped by Priya: 1 hand-over on its way was called off; nothing more will be handed over."},
		{"Priya", 2, 3, "Stopped by Priya: 2 runs in this chain were asked to stop, and 3 hand-overs on their way were called off; nothing more will be handed over."},
	} {
		if got := StoppedChainLine(c.who, c.asked, c.refused); got != c.want {
			t.Errorf("StoppedChainLine(%q, %d, %d) =\n %q\nwant\n %q", c.who, c.asked, c.refused, got, c.want)
		}
	}
}

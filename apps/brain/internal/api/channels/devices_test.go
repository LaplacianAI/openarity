package channels

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/custom"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/device"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/slack"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// deviceState is the fake store's devices. It keeps the refusals the queries
// make: a device links only to an app channel, a person's list holds their
// own, and a device is signed out by its owner or by who may.
type deviceState struct {
	linked  int64
	created []db.CreateDeviceParams
	listed  []db.ListDevicesParams
	rows    []db.ListDevicesRow
	err     error
	// stopErr is what signing a device out says of the runs it began.
	stopErr error
	out     []db.MarkDeviceSignedOutParams
}

func (f *fakeStore) CreateDevice(_ context.Context, arg db.CreateDeviceParams) (db.Device, error) {
	if f.devices.err != nil {
		return db.Device{}, f.devices.err
	}
	if !slices.ContainsFunc(f.channels, func(c db.Channel) bool {
		return c.ID == arg.ChannelID && c.TeamID == arg.TeamID && c.Provider == db.DeviceProvider
	}) {
		return db.Device{}, pgx.ErrNoRows
	}
	f.devices.created = append(f.devices.created, arg)
	until := time.Now().Add(time.Duration(arg.PassSeconds) * time.Second)
	return db.Device{ID: uuid.New(), PassExpiresAt: &until}, nil
}

func (f *fakeStore) CountLinkedDevices(context.Context, db.CountLinkedDevicesParams) (int64, error) {
	return f.devices.linked, f.devices.err
}

func (f *fakeStore) ListDevices(_ context.Context, arg db.ListDevicesParams) ([]db.ListDevicesRow, error) {
	f.devices.listed = append(f.devices.listed, arg)
	if f.devices.err != nil {
		return nil, f.devices.err
	}
	var out []db.ListDevicesRow
	for _, r := range f.devices.rows {
		if (arg.Owner == nil || r.Device.UserID == *arg.Owner) && len(out) < int(arg.PageSize) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeStore) SignOutDevice(_ context.Context, arg db.MarkDeviceSignedOutParams) (db.Device, error) {
	if f.devices.err != nil {
		return db.Device{}, f.devices.err
	}
	for _, r := range f.devices.rows {
		if r.Device.ID == arg.ID && r.Device.SignedOutAt == nil && (arg.AnyOwner || r.Device.UserID == arg.By) {
			f.devices.out = append(f.devices.out, arg)
			return r.Device, f.devices.stopErr
		}
	}
	return db.Device{}, pgx.ErrNoRows
}

// appTeam is a team with its app channel and one on Slack, and a member.
type appTeam struct {
	store      *fakeStore
	app, slack db.Channel
	member     *auth.User
	authz      *fakeAuthz
}

func newAppTeam() appTeam {
	team := uuid.New()
	a := appTeam{
		app:   db.Channel{ID: uuid.New(), TeamID: team, Provider: db.DeviceProvider, Name: "Openarity app"},
		slack: db.Channel{ID: uuid.New(), TeamID: team, Provider: "slack", Name: "support"},
		// A member's role as rbac.json grants it, as far as this package asks.
		member: memberOf(team, "member"), authz: &fakeAuthz{holds: []string{"run:write", "channel:read"}},
	}
	a.store = &fakeStore{channels: []db.Channel{a.app, a.slack}}
	return a
}

func (a appTeam) path(ch db.Channel, rest string) string {
	return "/teams/" + ch.TeamID.String() + "/channels/" + ch.ID.String() + "/devices" + rest
}

func appRegistry(t *testing.T) gateway.Registry {
	t.Helper()
	reg, err := gateway.NewRegistry(custom.New(), slack.New(), device.New())
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	return reg
}

func (a appTeam) do(t *testing.T, u *auth.User, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return callWith(t, appRegistry(t), "https://hooks.example", a.store, newFakeSecrets(), a.authz, u, method, path, body)
}

func challengeOf(secret string) string {
	h := sha256.Sum256([]byte(secret))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

func linkBody(name, platform, challenge string) string {
	b, _ := json.Marshal(map[string]string{"name": name, "platform": platform, "challenge": challenge})
	return string(b)
}

// row is a device of the channel, linked by u.
func (a appTeam) row(u *auth.User, name string, at time.Time) db.ListDevicesRow {
	return db.ListDevicesRow{
		Device: db.Device{
			ID: uuid.New(), TeamID: a.app.TeamID, ChannelID: a.app.ID, UserID: u.ID, Name: name, Platform: "macos",
			AppVersion: "0.1.0", LinkedAt: &at, LastSeenAt: &at, KeyHash: []byte("hash"),
		},
		OwnerName: u.Subject,
	}
}

func TestAMemberLinksTheComputerTheyAreAt(t *testing.T) {
	t.Parallel()

	a := newAppTeam()
	challenge := challengeOf("the app's secret")
	rec := a.do(t, a.member, http.MethodPost, a.path(a.app, ""), linkBody("  Sam's Mac ", "macos", challenge))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if got := rec.Result().Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control %q: a pass must not be kept by anything on its way", got)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	pass, isText := body["pass"].(string)
	if len(body) != 3 || !isText || body["id"] == "" || body["expires_at"] == "" {
		t.Errorf("body = %v, want id, pass and expires_at alone", body)
	}

	if len(a.store.devices.created) != 1 {
		t.Fatalf("%d devices made, want one", len(a.store.devices.created))
	}
	made := a.store.devices.created[0]
	want, _ := auth.HashDeviceSecret(auth.DevicePass, pass)
	if want == nil || !bytes.Equal(made.PassHash, want) {
		t.Error("what is stored is not the hash of the pass given")
	}
	if made.UserID != a.member.ID || made.TeamID != a.app.TeamID || made.ChannelID != a.app.ID ||
		made.Name != "Sam's Mac" || made.Platform != "macos" || made.PassSeconds != 60 ||
		base64.RawURLEncoding.EncodeToString(made.Challenge) != challenge {
		t.Errorf("made %+v, want the caller's, on the channel, for a minute, behind the challenge", made)
	}
}

// Each is refused for its own reason and before anything is made: a pass
// made and then refused would be one nobody is told of.
func TestALinkThatIsNotOneMakesNoDevice(t *testing.T) {
	t.Parallel()

	good := challengeOf("s")
	for name, c := range map[string]struct {
		body string
		want int
		says string
	}{
		"no name":                 {linkBody(" ", "macos", good), 400, "name"},
		"a name of two lines":     {linkBody("Sam's\nMac", "macos", good), 400, "name"},
		"a name too long":         {linkBody(strings.Repeat("m", 201), "macos", good), 400, "name"},
		"no system":               {linkBody("Mac", "", good), 400, "platform"},
		"another system":          {linkBody("Mac", "beos", good), 400, "platform"},
		"no challenge":            {linkBody("Mac", "macos", ""), 400, "challenge"},
		"a short challenge":       {linkBody("Mac", "macos", "c2hvcnQ"), 400, "challenge"},
		"not JSON":                {`{`, 400, ""},
		"an unknown field":        {`{"name":"Mac","platform":"macos","challenge":"` + good + `","user_id":"x"}`, 400, ""},
		"a field of another type": {`{"name":7}`, 400, ""},
	} {
		a := newAppTeam()
		rec := a.do(t, a.member, http.MethodPost, a.path(a.app, ""), c.body)
		if rec.Code != c.want || !strings.Contains(rec.Body.String(), c.says) {
			t.Errorf("%s: %d %q, want %d naming %q", name, rec.Code, rec.Body, c.want, c.says)
		}
		if len(a.store.devices.created) != 0 {
			t.Errorf("%s: a device was made", name)
		}
	}
}

func TestADeviceIsLinkedOnlyByAMemberWhoMayTalkOnTheAppChannel(t *testing.T) {
	t.Parallel()

	body := linkBody("Mac", "macos", challengeOf("s"))
	for name, c := range map[string]struct {
		change func(*appTeam)
		on     func(appTeam) db.Channel
		want   int
		says   string
	}{
		"on Slack":                           {nil, func(a appTeam) db.Channel { return a.slack }, 409, "slack"},
		"with 20 linked":                     {func(a *appTeam) { a.store.devices.linked = 20 }, nil, 409, "20 devices"},
		"by who may not talk":                {func(a *appTeam) { a.authz.holds = []string{"channel:read"} }, nil, 403, ""},
		"by a super admin who is in no team": {func(a *appTeam) { a.member = outsider(); a.authz.super = true }, nil, 403, "member"},
		"on a channel that is gone": {nil, func(a appTeam) db.Channel {
			return db.Channel{ID: uuid.New(), TeamID: a.app.TeamID}
		}, 404, ""},
		"with the database down": {func(a *appTeam) { a.store.devices.err = errAny }, nil, 500, ""},
	} {
		a := newAppTeam()
		if c.change != nil {
			c.change(&a)
		}
		on := a.app
		if c.on != nil {
			on = c.on(a)
		}
		rec := a.do(t, a.member, http.MethodPost, a.path(on, ""), body)
		if rec.Code != c.want || !strings.Contains(rec.Body.String(), c.says) {
			t.Errorf("%s: %d %q, want %d naming %q", name, rec.Code, rec.Body, c.want, c.says)
		}
		if len(a.store.devices.created) != 0 {
			t.Errorf("%s: a device was made", name)
		}
		if strings.Contains(rec.Body.String(), errAny.Error()) {
			t.Errorf("%s: the answer tells our own failure", name)
		}
	}
	a := newAppTeam()
	a.store.devices.linked = 19
	if rec := a.do(t, a.member, http.MethodPost, a.path(a.app, ""), body); rec.Code != 201 {
		t.Errorf("the 20th device: %d %s, want it linked", rec.Code, rec.Body)
	}
}

func TestAMemberSeesTheirOwnDevicesAndWhoMayChangeTheChannelSeesAll(t *testing.T) {
	t.Parallel()

	a := newAppTeam()
	other := memberOf(a.app.TeamID, "member")
	now := time.Date(2026, 12, 24, 1, 2, 3, 0, time.UTC)
	mine, theirs := a.row(a.member, "Mine", now), a.row(other, "Theirs", now)
	a.store.devices.rows = []db.ListDevicesRow{mine, theirs}

	list := func(u *auth.User, query string) (page struct {
		Items []struct {
			ID    uuid.UUID `json:"id"`
			Owner struct {
				UserID uuid.UUID `json:"user_id"`
			} `json:"owner"`
		} `json:"items"`
		Next string `json:"next_cursor"`
	},
	) {
		t.Helper()
		rec := a.do(t, u, http.MethodGet, a.path(a.app, query), "")
		if rec.Code != 200 {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		return page
	}

	if got := list(a.member, ""); len(got.Items) != 1 || got.Items[0].ID != mine.Device.ID {
		t.Errorf("a member's list = %+v, want their own alone", got.Items)
	}
	a.authz.holds = []string{"channel:write"}
	if got := list(a.member, ""); len(got.Items) != 2 || got.Items[1].Owner.UserID != other.ID || got.Next != "" {
		t.Errorf("an admin's list = %+v, want both and no more", got)
	}

	first := list(a.member, "?limit=1&status=linked&status=signed_out&q=%20mac%20")
	if len(first.Items) != 1 || first.Next == "" {
		t.Fatalf("a page of one = %+v, want one and a cursor", first)
	}
	asked := a.store.devices.listed[len(a.store.devices.listed)-1]
	if asked.Q != "mac" || !slices.Equal(asked.Statuses, []string{"linked", "signed_out"}) || asked.PageSize != 2 || asked.UseCursor {
		t.Errorf("asked for %+v, want the filters sent and one row more than the page", asked)
	}
	list(a.member, "?limit=1&cursor="+first.Next)
	asked = a.store.devices.listed[len(a.store.devices.listed)-1]
	if !asked.UseCursor || asked.AfterID != mine.Device.ID || !asked.AfterLinkedAt.Equal(now) {
		t.Errorf("the next page asks after %s at %s, want after the last one shown", asked.AfterID, asked.AfterLinkedAt)
	}
	if asked.Statuses == nil {
		t.Error("no status asked for is a null, which matches no row")
	}
}

func TestADeviceIsShownWithWhatAPersonNeedsToKnowIt(t *testing.T) {
	t.Parallel()

	a := newAppTeam()
	at := time.Date(2026, 12, 24, 1, 2, 3, 0, time.UTC)
	email := "sam@acme.test"
	linked, left, out := a.row(a.member, "Mac", at), a.row(a.member, "Old", at), a.row(a.member, "Lost", at)
	linked.OwnerName, linked.OwnerEmail = "Sam", &email
	left.Device.SignedOutAt, out.Device.SignedOutAt, out.SignedOutBy = &at, &at, "Priya"
	a.store.devices.rows = []db.ListDevicesRow{linked, left, out}

	rec := a.do(t, a.member, http.MethodGet, a.path(a.app, ""), "")
	var page struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || len(page.Items) != 3 {
		t.Fatalf("%d items, %v: %s", len(page.Items), err, rec.Body)
	}
	keys := []string{"app_version", "id", "last_seen_at", "linked_at", "name", "owner", "platform", "signed_out_at", "signed_out_by", "status"}
	for i, want := range []struct {
		status string
		by     any
	}{{"linked", nil}, {"signed_out", nil}, {"signed_out", "Priya"}} {
		got := page.Items[i]
		var has []string
		for k := range got {
			has = append(has, k)
		}
		slices.Sort(has)
		if !slices.Equal(has, keys) {
			t.Errorf("fields = %v, want %v", has, keys)
		}
		if got["status"] != want.status || got["signed_out_by"] != want.by || (got["signed_out_at"] == nil) != (want.status == "linked") {
			t.Errorf("device %d = %v, want %s by %v", i, got, want.status, want.by)
		}
	}
	owner, isObject := page.Items[0]["owner"].(map[string]any)
	if !isObject || len(owner) != 3 || owner["name"] != "Sam" || owner["email"] != email || owner["user_id"] != a.member.ID.String() {
		t.Errorf("owner = %v, want their id, name and email alone", owner)
	}
	if strings.Contains(rec.Body.String(), base64.StdEncoding.EncodeToString([]byte("hash"))) {
		t.Error("a key's hash is in the answer")
	}
}

func TestAListOfDevicesRefusesWhatItCannotRead(t *testing.T) {
	t.Parallel()

	for query, says := range map[string]string{
		"?status=lost":                   "status must be one of linked, signed_out",
		"?cursor=nope":                   "",
		"?limit=0":                       "",
		"?q=" + strings.Repeat("m", 201): "q is at most",
	} {
		a := newAppTeam()
		rec := a.do(t, a.member, http.MethodGet, a.path(a.app, query), "")
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), says) {
			t.Errorf("%.20s: %d %q, want 400 saying %q", query, rec.Code, rec.Body, says)
		}
		if len(a.store.devices.listed) != 0 {
			t.Errorf("%.20s: the list ran", query)
		}
	}
	a := newAppTeam()
	if rec := a.do(t, outsider(), http.MethodGet, a.path(a.app, ""), ""); rec.Code != 404 || len(a.store.devices.listed) != 0 {
		t.Errorf("an outsider: %d, %d lists; want 404 and none", rec.Code, len(a.store.devices.listed))
	}
	a.store.devices.err = errAny
	if rec := a.do(t, a.member, http.MethodGet, a.path(a.app, ""), ""); rec.Code != 500 {
		t.Errorf("the database down: %d, want 500", rec.Code)
	}
}

func TestADeviceIsSignedOutByItsOwnerOrWhoMayChangeTheChannel(t *testing.T) {
	t.Parallel()

	a := newAppTeam()
	other := memberOf(a.app.TeamID, "member")
	mine, theirs := a.row(a.member, "Mine", time.Now()), a.row(other, "Theirs", time.Now())
	a.store.devices.rows = []db.ListDevicesRow{mine, theirs}

	if rec := a.do(t, a.member, http.MethodDelete, a.path(a.app, "/"+mine.Device.ID.String()), ""); rec.Code != 204 {
		t.Errorf("their own: %d %s, want 204", rec.Code, rec.Body)
	}
	// Not theirs is not there: a 403 would say whose ids are real.
	if rec := a.do(t, a.member, http.MethodDelete, a.path(a.app, "/"+theirs.Device.ID.String()), ""); rec.Code != 404 {
		t.Errorf("another person's: %d %s, want 404", rec.Code, rec.Body)
	}
	if len(a.store.devices.out) != 1 || a.store.devices.out[0].By != a.member.ID || a.store.devices.out[0].AnyOwner {
		t.Fatalf("signed out %+v, want their own, by them", a.store.devices.out)
	}
	a.authz.holds = []string{"channel:write"}
	if rec := a.do(t, a.member, http.MethodDelete, a.path(a.app, "/"+theirs.Device.ID.String()), ""); rec.Code != 204 {
		t.Errorf("another person's, by who may change the channel: %d %s, want 204", rec.Code, rec.Body)
	}
	if out := a.store.devices.out; len(out) != 2 || out[1].By != a.member.ID || out[1].ChannelID != a.app.ID || out[1].TeamID != a.app.TeamID {
		t.Errorf("signed out %+v, want the other's on this channel, by the caller", out)
	}
}

// Who writes from the app is someone of the team, by their device's key. A
// sender let in there would be a person nobody can be.
func TestTheAppHasNoSendersToLetIn(t *testing.T) {
	t.Parallel()

	a := newAppTeam()
	a.authz.holds = []string{"channel:read", "sender:approve"}
	senders := func(ch db.Channel) string {
		return "/teams/" + ch.TeamID.String() + "/channels/" + ch.ID.String() + "/senders"
	}
	body := `{"sender_ref":"U1","user_id":"` + a.member.ID.String() + `"}`
	if rec := a.do(t, a.member, http.MethodPost, senders(a.app), body); rec.Code != 409 {
		t.Errorf("on the app: %d %s, want 409", rec.Code, rec.Body)
	}
	if rec := a.do(t, a.member, http.MethodPost, senders(a.slack), body); rec.Code == 409 {
		t.Errorf("on Slack: %d %s, want it not refused for this", rec.Code, rec.Body)
	}
}

func TestSigningOutSaysWhatWentWrongOnlyWhenTheDeviceIsStillLinked(t *testing.T) {
	t.Parallel()

	a := newAppTeam()
	mine := a.row(a.member, "Mine", time.Now())
	a.store.devices.rows = []db.ListDevicesRow{mine}
	path := a.path(a.app, "/"+mine.Device.ID.String())

	if rec := a.do(t, a.member, http.MethodDelete, a.path(a.app, "/nope"), ""); rec.Code != 400 {
		t.Errorf("an id that is none: %d, want 400", rec.Code)
	}
	// The key is gone, which is what was asked. A run that could not be told
	// to stop is ours to look into, not a reason to say it failed.
	a.store.devices.stopErr = fmt.Errorf("%w: %w", db.ErrStopPartWay, errAny)
	if rec := a.do(t, a.member, http.MethodDelete, path, ""); rec.Code != 204 {
		t.Errorf("signed out, a run not stopped: %d %s, want 204", rec.Code, rec.Body)
	}
	a.store.devices.err = errAny
	if rec := a.do(t, a.member, http.MethodDelete, path, ""); rec.Code != 500 || strings.Contains(rec.Body.String(), errAny.Error()) {
		t.Errorf("not signed out: %d %s, want 500 and no detail", rec.Code, rec.Body)
	}
}

// The app keeps no secret and nothing calls it, so making its channel, or a
// bot on it, must leave none: a secret nobody uses is one nobody rotates.
func TestTheAppsChannelAndItsBotsKeepNoSecret(t *testing.T) {
	t.Parallel()

	a := newAppTeam()
	a.store.channels = nil
	a.authz.holds = []string{"channel:write"}
	secrets := newFakeSecrets()
	do := func(path, body string) (int, map[string]any) {
		t.Helper()
		rec := callWith(t, appRegistry(t), "https://hooks.example", a.store, secrets, a.authz, a.member, http.MethodPost, path, body)
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil && rec.Code < 300 {
			t.Fatalf("%s: %v", rec.Body, err)
		}
		return rec.Code, out
	}
	base := "/teams/" + a.app.TeamID.String() + "/channels"
	helper, coder := uuid.NewString(), uuid.NewString()

	code, made := do(base, `{"provider":"device","name":"Openarity app","agent_id":"`+helper+`"}`)
	if code != 201 || made["connected"] != true || made["can_trigger_word"] != true {
		t.Fatalf("the channel: %d %v, want it made, connected, and its bots called by a word", code, made)
	}
	bots := fmt.Sprintf("%s/%v/bots", base, made["id"])
	code, bot := do(bots, `{"agent_id":"`+coder+`","trigger_word":"Coder"}`)
	if code != 201 || bot["connected"] != true {
		t.Fatalf("a bot: %d %v, want it added and connected", code, bot)
	}
	for what, got := range map[string]map[string]any{"the channel": made, "the bot": bot} {
		for _, k := range []string{"signing_secret", "hook_url"} {
			if v, there := got[k]; there && v != "" {
				t.Errorf("%s has %s %v", what, k, v)
			}
		}
	}
	if len(secrets.put) != 0 {
		t.Errorf("%d secrets kept, want none", len(secrets.put))
	}
	if code, _ := do(bots, `{"agent_id":"`+uuid.NewString()+`","trigger_word":"coder"}`); code != 409 {
		t.Errorf("a second bot called coder: %d, want 409: one sentence would call both", code)
	}
	if code, _ := do(bots, `{"agent_id":"`+uuid.NewString()+`"}`); code != 409 {
		t.Errorf("a second bot with no word: %d, want 409: two would hear what calls nobody", code)
	}
}

func TestTheAppsChannelRefusesSettingsItCannotKeep(t *testing.T) {
	t.Parallel()

	agent := uuid.NewString()
	for name, c := range map[string]struct{ more, says string }{
		"a signing secret":    {`"signing_secret":"mine"`, "signing_secret"},
		"where it answers":    {`"answers_in":"direct"`, "answers_in"},
		"a reply URL":         {`"reply_url":"https://a.example"`, ""},
		"credentials":         {`"credentials":{"bot_token":"x"}`, "credentials"},
		"a word of two words": {`"trigger_word":"release manager"`, ""},
	} {
		a := newAppTeam()
		a.store.channels = nil
		a.authz.holds = []string{"channel:write"}
		rec := a.do(t, a.member, http.MethodPost, "/teams/"+a.app.TeamID.String()+"/channels",
			`{"provider":"device","name":"App","agent_id":"`+agent+`",`+c.more+`}`)
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), c.says) {
			t.Errorf("%s: %d %q, want 400 saying %q", name, rec.Code, rec.Body, c.says)
		}
		if len(a.store.created) != 0 {
			t.Errorf("%s: the channel was made", name)
		}
	}
}

func TestASecondAppChannelIsRefusedAsOneATeamHas(t *testing.T) {
	t.Parallel()

	a := newAppTeam()
	a.authz.holds = []string{"channel:write"}
	a.store.err = &pgconn.PgError{Code: codeUniqueViolation, ConstraintName: oneDeviceChannel}
	rec := a.do(t, a.member, http.MethodPost, "/teams/"+a.app.TeamID.String()+"/channels",
		`{"provider":"device","name":"Another","agent_id":"`+uuid.NewString()+`"}`)
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "app channel already") {
		t.Errorf("%d %q, want 409 saying the team has one, not that the name is taken", rec.Code, rec.Body)
	}
}

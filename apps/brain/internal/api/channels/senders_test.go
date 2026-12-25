package channels

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/authz"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// --- the sender half of the fake store ---

type senderState struct {
	pending  []db.PendingSender
	approved []db.ChannelSender
	members  map[uuid.UUID]string
	// own are the refs let in as a channel user of their own.
	own map[string]bool
	// bound is who each ref speaks as now, for the rebind and remove checks.
	bound map[string]uuid.UUID

	approvals    []approval
	newApprovals []newApproval
	removals     []approval
	// teamAsked is every question put to the team's queue, cursor and all.
	teamAsked []db.ListTeamPendingSendersParams

	pendingErr  error
	approvedErr error
	memberErr   error
	boundErr    error
	// moved makes the conditional write match nothing, as it does when the
	// binding changed between the handler's check and its write.
	moved      bool
	rolesErr   error
	approveErr error
	removeErr  error
	// admitted is the "you're in" notice an approval wrote, 0 for none.
	admitted int64
	// keptRole is the role the sender's own channel user still has in the
	// team, "" for none; keptRoleErr fails its read. private is a move that
	// would carry someone's own conversations, so the store asks the caller.
	keptRole    string
	keptRoleErr error
	private     bool
}

type newApproval struct {
	channelID  uuid.UUID
	senderRef  string
	role, name string
	expected   *uuid.UUID
}

type approval struct {
	channelID uuid.UUID
	senderRef string
	userID    uuid.UUID
	expected  *uuid.UUID
	readAll   bool
}

func (f *fakeStore) ListPendingSenders(_ context.Context, arg db.ListPendingSendersParams) ([]db.PendingSender, error) {
	if f.senders.pendingErr != nil {
		return nil, f.senders.pendingErr
	}
	var out []db.PendingSender
	for _, p := range f.senders.pending {
		if p.ChannelID == arg.ChannelID {
			out = append(out, p)
		}
	}
	if n := int(arg.PageSize); n < len(out) {
		out = out[:n]
	}
	return out, nil
}

// ListTeamPendingSenders answers with every pending sender on one of the
// team's channels, in the order the test wrote them: the order is the
// query's, and the store tests hold it to that.
func (f *fakeStore) ListTeamPendingSenders(
	_ context.Context, arg db.ListTeamPendingSendersParams,
) ([]db.ListTeamPendingSendersRow, error) {
	f.senders.teamAsked = append(f.senders.teamAsked, arg)
	if f.senders.pendingErr != nil {
		return nil, f.senders.pendingErr
	}
	var out []db.ListTeamPendingSendersRow
	for _, p := range f.senders.pending {
		for _, c := range f.channels {
			if c.ID == p.ChannelID && c.TeamID == arg.TeamID {
				out = append(out, db.ListTeamPendingSendersRow{
					PendingSender: p, ChannelName: c.Name, ChannelProvider: c.Provider,
				})
			}
		}
	}
	if n := int(arg.PageSize); n < len(out) {
		out = out[:n]
	}
	return out, nil
}

func (f *fakeStore) ListChannelSenders(_ context.Context, arg db.ListChannelSendersParams) ([]db.ListChannelSendersRow, error) {
	if f.senders.approvedErr != nil {
		return nil, f.senders.approvedErr
	}
	var out []db.ListChannelSendersRow
	for _, s := range f.senders.approved {
		if s.ChannelID == arg.ChannelID {
			row := db.ListChannelSendersRow{ChannelSender: s, UserSubject: "sub-" + s.SenderRef, UserEmail: new("mail-" + s.SenderRef), ChannelUser: f.senders.own[s.SenderRef]}
			if role, ok := f.senders.members[s.UserID]; ok {
				row.Role = &role
			}
			out = append(out, row)
		}
	}
	if n := int(arg.PageSize); n < len(out) {
		out = out[:n]
	}
	return out, nil
}

func (f *fakeStore) FindTeamMember(_ context.Context, arg db.FindTeamMemberParams) (string, error) {
	if f.senders.memberErr != nil {
		return "", f.senders.memberErr
	}
	if role, ok := f.senders.members[arg.UserID]; ok {
		return role, nil
	}
	return "", pgx.ErrNoRows
}

func (f *fakeStore) FindChannelSender(_ context.Context, arg db.FindChannelSenderParams) (uuid.UUID, error) {
	if f.senders.boundErr != nil {
		return uuid.Nil, f.senders.boundErr
	}
	if id, ok := f.senders.bound[arg.SenderRef]; ok {
		return id, nil
	}
	return uuid.Nil, pgx.ErrNoRows
}

// The shipped roles, as rbac.json grants them. roles_test pins the file to
// these, so a test here that drifted from it would be testing another product.
var shippedRoles = map[string][]string{
	"guest":    {"run:write"},
	"member":   {"agent:write", "skill:write", "tool:write", "run:write"},
	"approver": {"agent:write", "skill:write", "tool:write", "run:write", "channel:read", "sender:approve"},
	"admin": {
		"agent:write", "tool:write", "skill:write", "channel:read", "channel:write", "sender:approve",
		"session:read_all", "membership:write", "user:read", "run:write", "team:settings",
	},
}

func (f *fakeStore) ListRolePermissions(_ context.Context, role string) ([]string, error) {
	if f.senders.rolesErr != nil {
		return nil, f.senders.rolesErr
	}
	return shippedRoles[role], nil
}

// BindSender asks mayReadAll only for a private move, as the store does,
// and refuses one the caller may not read, writing nothing.
func (f *fakeStore) BindSender(ctx context.Context, arg db.ApproveSenderParams, mayReadAll store.MayReadAll) (db.ApproveSenderRow, error) {
	if f.senders.approveErr != nil {
		return db.ApproveSenderRow{}, f.senders.approveErr
	}
	readAll := false
	if f.senders.private {
		ok, err := mayReadAll(ctx)
		if err != nil {
			return db.ApproveSenderRow{}, err
		}
		if !ok {
			return db.ApproveSenderRow{}, store.ErrPrivateHistory
		}
		readAll = true
	}
	if f.senders.moved {
		return db.ApproveSenderRow{}, nil
	}
	f.senders.approvals = append(f.senders.approvals, approval{
		channelID: arg.ChannelID, senderRef: arg.SenderRef, userID: arg.UserID, expected: arg.ExpectedHolder, readAll: readAll,
	})
	return db.ApproveSenderRow{Linked: 1, Admitted: f.senders.admitted}, nil
}

// BindSenderAsNew refuses a role the shipped ones do not name the way the
// foreign key does, so the handler's mapping of it is tested.
func (f *fakeStore) BindSenderAsNew(ctx context.Context, arg db.ApproveSenderAsNewParams, mayGrant store.MayGrant) (db.ApproveSenderAsNewRow, error) {
	if f.senders.approveErr != nil {
		return db.ApproveSenderAsNewRow{}, f.senders.approveErr
	}
	if f.senders.keptRoleErr != nil {
		return db.ApproveSenderAsNewRow{}, f.senders.keptRoleErr
	}
	if kept := f.senders.keptRole; kept != "" && kept != arg.Role {
		ok, err := mayGrant(ctx, kept)
		if err != nil {
			return db.ApproveSenderAsNewRow{}, err
		}
		if !ok {
			return db.ApproveSenderAsNewRow{}, store.ErrRoleNotCovered
		}
	}
	if _, ok := shippedRoles[arg.Role]; !ok {
		return db.ApproveSenderAsNewRow{}, &pgconn.PgError{Code: "23503", ConstraintName: "team_members_role_fkey"}
	}
	if f.senders.moved {
		return db.ApproveSenderAsNewRow{}, nil
	}
	f.senders.newApprovals = append(f.senders.newApprovals, newApproval{
		channelID: arg.ChannelID, senderRef: arg.SenderRef, role: arg.Role, name: arg.Name, expected: arg.ExpectedHolder,
	})
	return db.ApproveSenderAsNewRow{Linked: 1, Admitted: f.senders.admitted, UserID: uuid.New()}, nil
}

func (f *fakeStore) FindPendingSenderName(_ context.Context, arg db.FindPendingSenderNameParams) (string, error) {
	for _, p := range f.senders.pending {
		if p.ChannelID == arg.ChannelID && p.SenderRef == arg.SenderRef {
			return p.SenderName, nil
		}
	}
	return "", pgx.ErrNoRows
}

func (f *fakeStore) UnbindSender(_ context.Context, arg db.RemoveSenderParams) (bool, error) {
	if f.senders.removeErr != nil {
		return false, f.senders.removeErr
	}
	if f.senders.moved {
		return false, nil
	}
	f.senders.removals = append(f.senders.removals,
		approval{channelID: arg.ChannelID, senderRef: arg.SenderRef, expected: arg.ExpectedHolder})
	return true, nil
}

// --- the harness ---

// senderFixture is a team with one channel, one pending sender and one member
// who could be approved — the state every test below starts from.
type senderFixture struct {
	teamID    uuid.UUID
	channelID uuid.UUID
	userID    uuid.UUID
	store     *fakeStore
	authz     *fakeAuthz
	caller    *auth.User
}

func newSenderFixture(t *testing.T) *senderFixture {
	t.Helper()

	f := &senderFixture{teamID: uuid.New(), channelID: uuid.New(), userID: uuid.New()}
	f.store = &fakeStore{
		channels: []db.Channel{{
			ID: f.channelID, TeamID: f.teamID, Provider: "custom", Name: "support",
		}},
		senders: senderState{
			pending: []db.PendingSender{{
				ChannelID:  f.channelID,
				SenderRef:  "U01ABC",
				SenderName: "Asha Menon",
				FirstSeen:  time.Unix(1755412345, 0).UTC(),
				LastSeen:   time.Unix(1755412999, 0).UTC(),
				SeenCount:  3,
			}},
			members: map[uuid.UUID]string{f.userID: "member"},
		},
	}
	f.authz = &fakeAuthz{allowed: true}
	f.caller = memberOf(f.teamID, "admin")
	return f
}

func (f *senderFixture) base() string {
	return "/teams/" + f.teamID.String() + "/channels/" + f.channelID.String() + "/senders"
}

func (f *senderFixture) do(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return call(t, f.store, newFakeSecrets(), f.authz, f.caller, method, path, body)
}

func (f *senderFixture) approve(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	return f.do(t, http.MethodPost, f.base(), body)
}

func (f *senderFixture) approveUser(t *testing.T, ref string, userID uuid.UUID) *httptest.ResponseRecorder {
	t.Helper()
	return f.approve(t, `{"sender_ref":"`+ref+`","user_id":"`+userID.String()+`"}`)
}

func pendingPage(t *testing.T, rec *httptest.ResponseRecorder) api.Page[pendingSender] {
	t.Helper()

	var got api.Page[pendingSender]
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not a page of pending senders: %v (%s)", err, rec.Body)
	}
	return got
}

func sendersPage(t *testing.T, rec *httptest.ResponseRecorder) api.Page[channelSender] {
	t.Helper()

	var got api.Page[channelSender]
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not a page of senders: %v (%s)", err, rec.Body)
	}
	return got
}

// --- authorisation ---

// Reading the senders is channel:read and changing them is sender:approve,
// apart from channel:write: an approver may let a stranger in without being
// trusted to rewire the channel. The handler contains no check, because the
// guard runs first, so the guard is asked exactly once, for exactly that.
func TestEachSenderRouteNeedsItsOwnPermission(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		method  string
		suffix  string
		body    string
		needs   authz.Action
		granted int
	}{
		"list pending":  {http.MethodGet, "/pending", "", "channel:read", http.StatusOK},
		"list approved": {http.MethodGet, "", "", "channel:read", http.StatusOK},
		"approve":       {http.MethodPost, "", "", "sender:approve", http.StatusBadRequest},
		"remove":        {http.MethodDelete, "?ref=U01ABC", "", "sender:approve", http.StatusNoContent},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			refused := newSenderFixture(t)
			refused.authz.allowed = false
			if rec := refused.do(t, tc.method, refused.base()+tc.suffix, tc.body); rec.Code != http.StatusForbidden {
				t.Errorf("%s without %s = %d, want 403", name, tc.needs, rec.Code)
			}
			if len(refused.authz.asked) == 0 || refused.authz.asked[0] != tc.needs {
				t.Errorf("%s asked the guard first for %v, want %s", name, refused.authz.asked, tc.needs)
			}

			// And the same request with the permission does not 403, so the
			// test above is about the permission rather than about the route
			// being broken.
			granted := newSenderFixture(t)
			if rec := granted.do(t, tc.method, granted.base()+tc.suffix, tc.body); rec.Code == http.StatusForbidden {
				t.Errorf("%s with %s = 403", name, tc.needs)
			}
		})
	}
}

// These routes are team-scoped, so a refusal comes from Can rather than from a
// membership check — and a stranger to a real team is refused exactly as
// anyone naming a team that does not exist. Both are 403 with the same body,
// so neither answer says whether the id is real.
//
// That differs from the member-scoped GET /teams/{id}/channels, which answers
// 404 for both. Either is fine; answering differently for the two would not
// be.
func TestARefusalDoesNotSayWhetherTheTeamExists(t *testing.T) {
	t.Parallel()

	stranger := newSenderFixture(t)
	stranger.authz.allowed = false
	stranger.caller = outsider()
	real := stranger.do(t, http.MethodGet, stranger.base()+"/pending", "")

	imaginary := newSenderFixture(t)
	imaginary.authz.allowed = false
	imaginary.caller = outsider()
	path := "/teams/" + uuid.New().String() + "/channels/" + uuid.New().String() + "/senders/pending"
	invented := imaginary.do(t, http.MethodGet, path, "")

	if real.Code != invented.Code || real.Body.String() != invented.Body.String() {
		t.Errorf("a real team answered %d %q and an invented one %d %q",
			real.Code, real.Body, invented.Code, invented.Body)
	}
	if real.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", real.Code)
	}
}

// The guard authorised the caller for the team in the path, not for this
// channel. Without the cross-team check an admin of any team could read and
// approve senders on any channel by naming their own team in the URL.
func TestAChannelInAnotherTeamIsNotFound(t *testing.T) {
	t.Parallel()

	for name, method := range map[string]string{
		"list pending":  http.MethodGet,
		"list approved": "GET-approved",
		"approve":       http.MethodPost,
		"remove":        http.MethodDelete,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newSenderFixture(t)
			// The channel exists, but it belongs to somebody else.
			f.store.channels[0].TeamID = uuid.New()

			path := f.base()
			body := ""
			switch method {
			case http.MethodPost:
				body = `{"sender_ref":"U01ABC","user_id":"` + f.userID.String() + `"}`
			case http.MethodDelete:
				path += "?ref=U01ABC"
			case http.MethodGet:
				path += "/pending"
			case "GET-approved":
				method = http.MethodGet
			}

			if rec := f.do(t, method, path, body); rec.Code != http.StatusNotFound {
				t.Errorf("%s on another team's channel = %d, want 404", name, rec.Code)
			}
			if n := len(f.store.senders.approvals) + len(f.store.senders.removals); n != 0 {
				t.Errorf("the write went through anyway (%d calls)", n)
			}
		})
	}
}

func TestAChannelThatDoesNotExistIsNotFound(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	path := "/teams/" + f.teamID.String() + "/channels/" + uuid.New().String() + "/senders/pending"

	if rec := f.do(t, http.MethodGet, path, ""); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestAMalformedChannelIDIsRefused(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	path := "/teams/" + f.teamID.String() + "/channels/not-a-uuid/senders/pending"

	if rec := f.do(t, http.MethodGet, path, ""); rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

// --- the pending queue ---

func TestPendingSendersComeBackAsAPage(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)

	rec := f.do(t, http.MethodGet, f.base()+"/pending", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}

	page := pendingPage(t, rec)
	if len(page.Items) != 1 {
		t.Fatalf("%d pending senders, want 1", len(page.Items))
	}

	got := page.Items[0]
	switch {
	case got.SenderRef != "U01ABC":
		t.Errorf("SenderRef = %q", got.SenderRef)
	case got.SenderName != "Asha Menon":
		t.Errorf("SenderName = %q", got.SenderName)
	case got.SeenCount != 3:
		t.Errorf("SeenCount = %d, want 3", got.SeenCount)
	case got.FirstSeen.IsZero() || got.LastSeen.IsZero():
		t.Errorf("timestamps = %v / %v", got.FirstSeen, got.LastSeen)
	}
}

// jq '.items | length' fails on null, so the slice is never nil.
func TestAnEmptyQueueReturnsAnEmptyArray(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	f.store.senders.pending = nil

	body := f.do(t, http.MethodGet, f.base()+"/pending", "").Body.String()
	if strings.Contains(body, `"items":null`) {
		t.Errorf("body %q has a null items array", body)
	}
}

// A display name is typed by the person speaking, on every platform. It is
// returned as data — JSON-encoded, never interpolated — so a name full of
// quotes and control characters produces a body that still parses.
func TestAHostileDisplayNameIsReturnedAsData(t *testing.T) {
	t.Parallel()

	hostile := `","admin":true,"x":"` + "\t" + `<script>`

	f := newSenderFixture(t)
	f.store.senders.pending[0].SenderName = hostile

	rec := f.do(t, http.MethodGet, f.base()+"/pending", "")
	page := pendingPage(t, rec)

	if len(page.Items) != 1 {
		t.Fatalf("the body did not survive a hostile name: %s", rec.Body)
	}
	if page.Items[0].SenderName != hostile {
		t.Errorf("SenderName = %q, want it round-tripped unchanged", page.Items[0].SenderName)
	}
}

func TestApprovedSendersComeBackAsAPage(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	f.store.senders.approved = []db.ChannelSender{{
		ChannelID: f.channelID, SenderRef: "U01ABC", UserID: f.userID,
		CreatedAt: time.Unix(1755412345, 0).UTC(),
	}}

	rec := f.do(t, http.MethodGet, f.base(), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}

	page := sendersPage(t, rec)
	if len(page.Items) != 1 {
		t.Fatalf("%d senders, want 1", len(page.Items))
	}
	if page.Items[0].UserID != f.userID {
		t.Errorf("UserID = %s, want %s", page.Items[0].UserID, f.userID)
	}
}

// Whose account a sender speaks as is told by its email and sign-in id, as a
// name is its owner's to choose; someone let in as themselves has neither.
func TestApprovedSendersSayWhoseAccountTheySpeakAs(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	f.store.senders.own = map[string]bool{"U02": true}
	for _, ref := range []string{"U01", "U02"} {
		f.store.senders.approved = append(f.store.senders.approved, db.ChannelSender{ChannelID: f.channelID, SenderRef: ref, UserID: f.userID})
	}
	page := sendersPage(t, f.do(t, http.MethodGet, f.base(), ""))
	if len(page.Items) != 2 {
		t.Fatalf("%d senders, want 2", len(page.Items))
	}
	if s := page.Items[0]; s.Email == nil || *s.Email != "mail-U01" || s.Subject == nil || *s.Subject != "sub-U01" {
		t.Errorf("a member's account is %v, %v", s.Email, s.Subject)
	}
	if s := page.Items[1]; s.Email != nil || s.Subject != nil {
		t.Errorf("a channel user's account is %v, %v; want neither", s.Email, s.Subject)
	}
}

func TestAListFailureIsReported(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	f.store.senders.pendingErr = errAny

	if rec := f.do(t, http.MethodGet, f.base()+"/pending", ""); rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
}

// --- approving ---

func TestApprovingLinksTheSenderToTheUser(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)

	if rec := f.approveUser(t, "U01ABC", f.userID); rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204: %s", rec.Code, rec.Body)
	}

	if len(f.store.senders.approvals) != 1 {
		t.Fatalf("made %d approvals, want 1", len(f.store.senders.approvals))
	}
	got := f.store.senders.approvals[0]
	switch {
	case got.channelID != f.channelID:
		t.Errorf("channelID = %s, want %s", got.channelID, f.channelID)
	case got.senderRef != "U01ABC":
		t.Errorf("senderRef = %q", got.senderRef)
	case got.userID != f.userID:
		t.Errorf("userID = %s, want %s", got.userID, f.userID)
	}
}

// Approving grants a voice in this team. Somebody outside it must not be
// nameable, or approval becomes a way to add a member without membership:write.
func TestApprovingRejectsAUserOutsideTheTeam(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	stranger := uuid.New()

	if rec := f.approveUser(t, "U01ABC", stranger); rec.Code != http.StatusBadRequest {
		t.Errorf("approving an outsider = %d, want 400", rec.Code)
	}
	if len(f.store.senders.approvals) != 0 {
		t.Error("the approval went through anyway")
	}
}

func TestApprovingRejectsAnIncompleteBody(t *testing.T) {
	t.Parallel()

	for name, body := range map[string]string{
		"no sender_ref":    `{"user_id":"11111111-1111-1111-1111-111111111111"}`,
		"empty sender_ref": `{"sender_ref":"","user_id":"11111111-1111-1111-1111-111111111111"}`,
		"blank sender_ref": `{"sender_ref":"   ","user_id":"11111111-1111-1111-1111-111111111111"}`,
		"no user_id":       `{"sender_ref":"U01ABC"}`,
		"zero user_id":     `{"sender_ref":"U01ABC","user_id":"00000000-0000-0000-0000-000000000000"}`,
		"not an object":    `[]`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newSenderFixture(t)
			rec := f.approve(t, body)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("%s = %d, want 400", name, rec.Code)
			}
			if len(f.store.senders.approvals) != 0 {
				t.Errorf("%s was written anyway", name)
			}

			// A missing field must not be reported as a membership problem.
			// Dropping the explicit check still gives 400 — the membership
			// lookup finds nothing for the zero uuid — so only the message
			// distinguishes "you forgot it" from "they are not in the team",
			// and that is the whole reason the check is there.
			if strings.Contains(name, "user_id") &&
				strings.Contains(rec.Body.String(), "not in this team") {
				t.Errorf("%s was reported as %q", name, strings.TrimSpace(rec.Body.String()))
			}
		})
	}
}

// The same bound the gateway refuses at. An admin cannot put a row into the
// table that the column would reject, and the failure is theirs to read
// rather than a 500.
func TestApprovingRejectsAnOversizedRef(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	huge := strings.Repeat("u", 257)

	if rec := f.approveUser(t, huge, f.userID); rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
	if len(f.store.senders.approvals) != 0 {
		t.Error("an oversized ref was written")
	}
}

// An admin who already knows a provider id may link it before its owner has
// ever spoken, which is how a channel is set up without a stranger's message
// sitting in a queue first.
func TestApprovingARefThatWasNeverPendingIsAllowed(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)

	if rec := f.approveUser(t, "U-NEVER-SEEN", f.userID); rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204: %s", rec.Code, rec.Body)
	}
}

func TestAFailedApprovalIsReported(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	f.store.senders.approveErr = errAny

	if rec := f.approveUser(t, "U01ABC", f.userID); rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
}

// The membership lookup failing is not the same as the user not being a
// member: one is our database, the other is the caller's mistake.
func TestAFailedMembershipLookupIsNotABadRequest(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	f.store.senders.memberErr = errAny

	if rec := f.approveUser(t, "U01ABC", f.userID); rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
}

// --- removing ---

func TestRemovingUnlinksTheSender(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)

	if rec := f.do(t, http.MethodDelete, f.base()+"?ref=U01ABC", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204: %s", rec.Code, rec.Body)
	}
	if len(f.store.senders.removals) != 1 {
		t.Fatalf("made %d removals, want 1", len(f.store.senders.removals))
	}
	if got := f.store.senders.removals[0]; got.senderRef != "U01ABC" || got.channelID != f.channelID {
		t.Errorf("removed %+v", got)
	}
}

// The ref is a query parameter and not a path segment because a ref is
// provider-controlled text. url.PathEscape leaves dots alone and the mux
// redirects "." and ".." before any handler runs, so a sender with one of
// those refs could never be removed.
func TestARefThePathCouldNotCarryStillWorks(t *testing.T) {
	t.Parallel()

	for name, ref := range map[string]string{
		"a slash":      "team/alice",
		"dot dot":      "..",
		"a single dot": ".",
		"a space":      "Asha Menon",
		"a percent":    "100%",
		"a hash":       "a#b",
		"an ampersand": "a&ref=b",
		"non-ascii":    "señor",
		"slack style":  "C123:1699999999.000100",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newSenderFixture(t)
			path := f.base() + "?ref=" + url.QueryEscape(ref)

			if rec := f.do(t, http.MethodDelete, path, ""); rec.Code != http.StatusNoContent {
				t.Fatalf("removing %q = %d, want 204", ref, rec.Code)
			}
			if len(f.store.senders.removals) != 1 {
				t.Fatalf("made %d removals for %q", len(f.store.senders.removals), ref)
			}
			if got := f.store.senders.removals[0].senderRef; got != ref {
				t.Errorf("removed %q, want %q — the ref was mangled in transit", got, ref)
			}
		})
	}
}

func TestRemovingNeedsARef(t *testing.T) {
	t.Parallel()

	for name, query := range map[string]string{
		"no ref at all": "",
		"an empty ref":  "?ref=",
		"a blank ref":   "?ref=%20%20",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newSenderFixture(t)
			if rec := f.do(t, http.MethodDelete, f.base()+query, ""); rec.Code != http.StatusBadRequest {
				t.Errorf("%s = %d, want 400", name, rec.Code)
			}
			if len(f.store.senders.removals) != 0 {
				t.Errorf("%s removed something", name)
			}
		})
	}
}

// Removing somebody who was never linked is success, not 404. The caller
// asked for a state and that state holds — and a 404 would let an admin probe
// which provider ids are linked one request at a time.
func TestRemovingSomebodyWhoWasNeverLinkedIsSuccess(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)

	if rec := f.do(t, http.MethodDelete, f.base()+"?ref=U-NEVER-SEEN", ""); rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204", rec.Code)
	}
}

func TestAFailedRemovalIsReported(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	f.store.senders.removeErr = errAny

	if rec := f.do(t, http.MethodDelete, f.base()+"?ref=U01ABC", ""); rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
}

// --- the secret still never leaks ---

// Every route in this package is checked for it, including the ones added
// after the rule was written.
func TestNoSenderResponseCarriesASecret(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, f.base() + "/pending", ""},
		{http.MethodGet, f.base(), ""},
		{http.MethodPost, f.base(), `{"sender_ref":"U01ABC","user_id":"` + f.userID.String() + `"}`},
		{http.MethodDelete, f.base() + "?ref=U01ABC", ""},
	} {
		rec := f.do(t, tc.method, tc.path, tc.body)
		if strings.Contains(rec.Body.String(), secretPrefix) {
			t.Errorf("%s %s answered with something that looks like a secret: %s",
				tc.method, tc.path, rec.Body)
		}
	}
}

// --- paging ---

func TestPendingSendersPageFromACursor(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	f.store.senders.pending = nil
	for i, ref := range []string{"u-1", "u-2", "u-3"} {
		f.store.senders.pending = append(f.store.senders.pending, db.PendingSender{
			ChannelID: f.channelID, SenderRef: ref, SenderName: ref,
			FirstSeen: time.Unix(int64(1755412345-i*60), 0).UTC(),
			SeenCount: 1,
		})
	}

	first := pendingPage(t, f.do(t, http.MethodGet, f.base()+"/pending?limit=2", ""))
	if len(first.Items) != 2 {
		t.Fatalf("%d items on the first page, want 2", len(first.Items))
	}
	if first.NextCursor == nil {
		t.Fatal("no cursor when a page was trimmed")
	}

	// The cursor has to survive the round trip and reach the query, or paging
	// silently restarts from the top and a caller loops forever.
	f.store.senders.pending = nil
	rec := f.do(t, http.MethodGet, f.base()+"/pending?limit=2&cursor="+url.QueryEscape(*first.NextCursor), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
}

func TestApprovedSendersPageFromACursor(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	for i, ref := range []string{"u-1", "u-2", "u-3"} {
		f.store.senders.approved = append(f.store.senders.approved, db.ChannelSender{
			ChannelID: f.channelID, SenderRef: ref, UserID: f.userID,
			CreatedAt: time.Unix(int64(1755412345-i*60), 0).UTC(),
		})
	}

	first := sendersPage(t, f.do(t, http.MethodGet, f.base()+"?limit=2", ""))
	if len(first.Items) != 2 || first.NextCursor == nil {
		t.Fatalf("first page = %d items, cursor %v", len(first.Items), first.NextCursor)
	}

	rec := f.do(t, http.MethodGet, f.base()+"?limit=2&cursor="+url.QueryEscape(*first.NextCursor), "")
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
}

// A cursor is opaque to the caller, so a mangled one is their mistake to read
// rather than a 500 that says nothing.
func TestAMangledCursorIsRefused(t *testing.T) {
	t.Parallel()

	for name, path := range map[string]string{
		"pending":  "/pending?cursor=not-base64",
		"approved": "?cursor=not-base64",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newSenderFixture(t)
			if rec := f.do(t, http.MethodGet, f.base()+path, ""); rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", rec.Code)
			}
		})
	}
}

func TestAnUnreadableLimitIsRefused(t *testing.T) {
	t.Parallel()

	for name, path := range map[string]string{
		"pending":  "/pending?limit=lots",
		"approved": "?limit=lots",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newSenderFixture(t)
			if rec := f.do(t, http.MethodGet, f.base()+path, ""); rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", rec.Code)
			}
		})
	}
}

// Reading the channel failing is our problem, and it is not the same as the
// channel being gone: a 404 would tell a caller their id is wrong when the
// database is merely unreachable.
func TestAFailedChannelLookupIsNotAFourOhFour(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	f.store.err = errAny

	if rec := f.do(t, http.MethodGet, f.base()+"/pending", ""); rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
}

func TestAFailedApprovedListIsReported(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	f.store.senders.approvedErr = errAny

	if rec := f.do(t, http.MethodGet, f.base(), ""); rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
}

// --- the branches that cannot be reached ---

// MapPage only fails when a cursor will not marshal, and these two are plain
// structs of a time and a string. The handlers still check the error, because
// deleting error handling to raise a coverage number is how the one case that
// could fail stops being handled.
//
// This is the assumption those unreachable branches rest on. If somebody puts
// a channel, a func or a NaN in a cursor, this fails rather than the branch
// quietly becoming live.
func TestEveryCursorInThisPackageCanBeEncoded(t *testing.T) {
	t.Parallel()

	for name, cursor := range map[string]any{
		"pending":  pendingCursor{FirstSeen: time.Now(), Ref: "u-1"},
		"approved": senderCursor{CreatedAt: time.Now(), Ref: "u-1"},
		"channel":  channelCursor{CreatedAt: time.Now(), ID: uuid.New()},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if _, err := api.EncodeCursor(cursor); err != nil {
				t.Errorf("a %s cursor no longer encodes: %v — the handler branch that "+
					"handles this is now reachable and needs a test", name, err)
			}
		})
	}
}

// --- who an approver may let a sender speak as ---

// asRole makes the fixture's caller hold role, with Can answered from that
// role's real grants for the guard and the handler alike, and returns the
// ids of a member, an approver and an admin of the team besides the caller.
func (f *senderFixture) asRole(role string) (member, approver, admin uuid.UUID) {
	f.caller = memberOf(f.teamID, role)
	f.authz = &fakeAuthz{holds: shippedRoles[role]}
	member, approver, admin = uuid.New(), uuid.New(), uuid.New()
	f.store.senders.members = map[uuid.UUID]string{
		member: "member", approver: "approver", admin: "admin", f.caller.ID: role,
	}
	return member, approver, admin
}

// sender:approve is apart from membership:write, so the approve route is the
// only thing between an approver and a stranger speaking as an admin. A user
// may be spoken for only by someone holding everything they hold.
func TestASenderMaySpeakOnlyAsSomeoneTheCallerCovers(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		caller string
		target func(member, approver, admin, self uuid.UUID) uuid.UUID
		want   int
	}{
		"an approver, as a member":    {"approver", func(m, _, _, _ uuid.UUID) uuid.UUID { return m }, http.StatusNoContent},
		"an approver, as an approver": {"approver", func(_, ap, _, _ uuid.UUID) uuid.UUID { return ap }, http.StatusNoContent},
		// On their word alone, it would be theirs to read what is known of it.
		"an approver, as themselves": {"approver", func(_, _, _, s uuid.UUID) uuid.UUID { return s }, http.StatusForbidden},
		"an admin, as themselves":    {"admin", func(_, _, _, s uuid.UUID) uuid.UUID { return s }, http.StatusNoContent},
		"an approver, as an admin":   {"approver", func(_, _, ad, _ uuid.UUID) uuid.UUID { return ad }, http.StatusForbidden},
		"an admin, as an admin":      {"admin", func(_, _, ad, _ uuid.UUID) uuid.UUID { return ad }, http.StatusNoContent},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newSenderFixture(t)
			member, approver, admin := f.asRole(tc.caller)
			target := tc.target(member, approver, admin, f.caller.ID)

			rec := f.approveUser(t, "U01ABC", target)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.want, rec.Body)
			}
			// A refusal has to do nothing, not merely answer nothing.
			if bound := len(f.store.senders.approvals); (tc.want == http.StatusForbidden) != (bound == 0) {
				t.Errorf("%d approvals written for a %d", bound, rec.Code)
			}
		})
	}
}

// What agents know of an account is its user's to read and delete, so nobody
// makes one their own who may not read every conversation: said so, with who
// may. One that is theirs already stays so.
func TestAnAccountIsNotMadeYourOwnOnYourWordAlone(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		holder func(member, self uuid.UUID) uuid.UUID
		want   int
	}{
		"nobody's":       {func(_, _ uuid.UUID) uuid.UUID { return uuid.Nil }, http.StatusForbidden},
		"a member's":     {func(m, _ uuid.UUID) uuid.UUID { return m }, http.StatusForbidden},
		"already theirs": {func(_, s uuid.UUID) uuid.UUID { return s }, http.StatusNoContent},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newSenderFixture(t)
			member, _, _ := f.asRole("approver")
			if h := tc.holder(member, f.caller.ID); h != uuid.Nil {
				f.store.senders.bound = map[string]uuid.UUID{"U01ABC": h}
			}
			rec := f.approveUser(t, "U01ABC", f.caller.ID)
			if rec.Code != tc.want || (tc.want == http.StatusForbidden) != (len(f.store.senders.approvals) == 0) {
				t.Errorf("approve = %d %s with %d written, want %d", rec.Code, rec.Body, len(f.store.senders.approvals), tc.want)
			}
			if tc.want == http.StatusForbidden && (!strings.Contains(rec.Body.String(), "as yourself") || !strings.Contains(rec.Body.String(), "session:read_all")) {
				t.Errorf("the refusal says %q; want why, and who may", rec.Body)
			}
		})
	}
	t.Run("whether they may cannot be read", func(t *testing.T) {
		t.Parallel()
		f := newSenderFixture(t)
		f.asRole("admin")
		// The guard's question and the role's own come first.
		f.authz.err, f.authz.failFrom = errors.New("connection reset"), len(shippedRoles["admin"])+2
		rec := f.approveUser(t, "U01ABC", f.caller.ID)
		if last := f.authz.asked[len(f.authz.asked)-1]; rec.Code != http.StatusInternalServerError || len(f.store.senders.approvals) != 0 || last != "session:read_all" {
			t.Errorf("approve = %d with %d written, last asked %q; want 500 and nothing written", rec.Code, len(f.store.senders.approvals), last)
		}
	})
}

// Approving a ref already bound to somebody takes it from them, and removing
// one cuts them off. Both are refused when the caller does not cover whoever
// holds the ref now; neither changes anything when refused.
func TestASenderBoundToSomeoneTheCallerDoesNotCoverStaysTheirs(t *testing.T) {
	t.Parallel()

	t.Run("rebinding it", func(t *testing.T) {
		t.Parallel()
		f := newSenderFixture(t)
		member, _, admin := f.asRole("approver")
		f.store.senders.bound = map[string]uuid.UUID{"U01ABC": admin}

		if rec := f.approveUser(t, "U01ABC", member); rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (%s)", rec.Code, rec.Body)
		}
		if len(f.store.senders.approvals) != 0 {
			t.Error("the admin's binding was overwritten")
		}
	})

	t.Run("removing it", func(t *testing.T) {
		t.Parallel()
		f := newSenderFixture(t)
		_, _, admin := f.asRole("approver")
		f.store.senders.bound = map[string]uuid.UUID{"U01ABC": admin}

		if rec := f.do(t, http.MethodDelete, f.base()+"?ref=U01ABC", ""); rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (%s)", rec.Code, rec.Body)
		}
		if len(f.store.senders.removals) != 0 {
			t.Error("the admin's binding was removed")
		}
	})

	// The rule protects the holder; it does not freeze every binding.
	for name, holder := range map[string]func(member, self uuid.UUID) uuid.UUID{
		"a member's":                     func(m, _ uuid.UUID) uuid.UUID { return m },
		"somebody no longer in the team": func(uuid.UUID, uuid.UUID) uuid.UUID { return uuid.New() },
	} {
		t.Run("removing "+name, func(t *testing.T) {
			t.Parallel()
			f := newSenderFixture(t)
			member, _, _ := f.asRole("approver")
			f.store.senders.bound = map[string]uuid.UUID{"U01ABC": holder(member, f.caller.ID)}

			if rec := f.do(t, http.MethodDelete, f.base()+"?ref=U01ABC", ""); rec.Code != http.StatusNoContent {
				t.Fatalf("status = %d, want 204 (%s)", rec.Code, rec.Body)
			}
		})
	}

	t.Run("an admin moving an admin's binding", func(t *testing.T) {
		t.Parallel()
		f := newSenderFixture(t)
		member, _, admin := f.asRole("admin")
		f.store.senders.bound = map[string]uuid.UUID{"U01ABC": admin}

		if rec := f.approveUser(t, "U01ABC", member); rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (%s)", rec.Code, rec.Body)
		}
	})
}

// A read that fails is unknown, not denied: a 500, and nothing written.
func TestAFailedCoverCheckIsAnErrorAndChangesNothing(t *testing.T) {
	t.Parallel()

	boom := errors.New("the database went away")
	for name, tc := range map[string]struct {
		breakIt func(f *senderFixture)
		remove  bool
	}{
		"the target's role": {func(f *senderFixture) { f.store.senders.rolesErr = boom }, false},
		// The guard asks first; fail only the handler's question after it.
		"the caller's permissions": {func(f *senderFixture) { f.authz.err, f.authz.failFrom = boom, 2 }, false},
		"the binding, on approve":  {func(f *senderFixture) { f.store.senders.boundErr = boom }, false},
		"the binding, on remove":   {func(f *senderFixture) { f.store.senders.boundErr = boom }, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newSenderFixture(t)
			member, _, _ := f.asRole("approver")
			tc.breakIt(f)

			var rec *httptest.ResponseRecorder
			if tc.remove {
				f.store.senders.bound = map[string]uuid.UUID{"U01ABC": member}
				rec = f.do(t, http.MethodDelete, f.base()+"?ref=U01ABC", "")
			} else {
				rec = f.approveUser(t, "U01ABC", member)
			}
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500 (%s)", rec.Code, rec.Body)
			}
			if len(f.store.senders.approvals)+len(f.store.senders.removals) != 0 {
				t.Error("a binding changed after a failed check")
			}
		})
	}
}

// The check and the write are two statements, so the write names the holder
// the check read: nil for a ref read as unbound, the holder otherwise. A write
// that finds the binding moved since answers 409, so nobody is told a change
// happened that did not.
func TestTheWriteNamesTheHolderTheCheckRead(t *testing.T) {
	t.Parallel()

	t.Run("an unbound ref", func(t *testing.T) {
		t.Parallel()
		f := newSenderFixture(t)
		member, _, _ := f.asRole("approver")
		if rec := f.approveUser(t, "U01ABC", member); rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
		}
		if got := f.store.senders.approvals[0].expected; got != nil {
			t.Errorf("expected holder = %s, want none", got)
		}
	})

	for name, remove := range map[string]bool{"approving": false, "removing": true} {
		t.Run(name+" a bound ref", func(t *testing.T) {
			t.Parallel()
			f := newSenderFixture(t)
			member, approver, _ := f.asRole("approver")
			f.store.senders.bound = map[string]uuid.UUID{"U01ABC": approver}

			var rec *httptest.ResponseRecorder
			var got []approval
			if remove {
				rec = f.do(t, http.MethodDelete, f.base()+"?ref=U01ABC", "")
				got = f.store.senders.removals
			} else {
				rec = f.approveUser(t, "U01ABC", member)
				got = f.store.senders.approvals
			}
			if rec.Code != http.StatusNoContent {
				t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
			}
			if len(got) != 1 || got[0].expected == nil || *got[0].expected != approver {
				t.Errorf("the write named %+v, want the holder that was checked, %s", got, approver)
			}
		})

		t.Run(name+" a binding that moved", func(t *testing.T) {
			t.Parallel()
			f := newSenderFixture(t)
			member, _, _ := f.asRole("approver")
			f.store.senders.bound = map[string]uuid.UUID{"U01ABC": member}
			f.store.senders.moved = true

			var rec *httptest.ResponseRecorder
			if remove {
				rec = f.do(t, http.MethodDelete, f.base()+"?ref=U01ABC", "")
			} else {
				rec = f.approveUser(t, "U01ABC", member)
			}
			if rec.Code != http.StatusConflict {
				t.Errorf("status = %d, want 409 (%s)", rec.Code, rec.Body)
			}
		})
	}
}

// --- the team's queue ---

func (f *senderFixture) teamQueue(t *testing.T, query string) *httptest.ResponseRecorder {
	t.Helper()
	return f.do(t, http.MethodGet, "/teams/"+f.teamID.String()+"/senders/pending"+query, "")
}

// Each item is the channel's pending sender as the channel's own queue
// draws it, with the channel it waits on, since approving is done there.
func TestTheTeamQueueNamesEachSendersChannel(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	rec := f.teamQueue(t, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}

	want := `{"items":[{"sender_ref":"U01ABC","sender_name":"Asha Menon","seen_count":3,` +
		`"first_seen":"2025-08-17T06:32:25Z","last_seen":"2025-08-17T06:43:19Z",` +
		`"channel_id":"` + f.channelID.String() + `","channel_name":"support","channel_provider":"custom"}]}`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("body =\n %s\nwant\n %s", got, want)
	}
	if len(f.store.senders.teamAsked) != 1 || f.store.senders.teamAsked[0].TeamID != f.teamID {
		t.Errorf("the queue was asked %+v, want once, for team %s", f.store.senders.teamAsked, f.teamID)
	}
}

// The next page starts after the last row's time, channel and ref, all
// three: the ref alone is unique only within its channel.
func TestTheTeamQueuePagesFromTheLastRowsThreeKeys(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	other := uuid.New()
	f.store.channels = append(f.store.channels, db.Channel{ID: other, TeamID: f.teamID, Provider: "slack", Name: "sales"})
	first := f.store.senders.pending[0]
	f.store.senders.pending = append(f.store.senders.pending, db.PendingSender{
		ChannelID: other, SenderRef: "U01ABC", SenderName: "Someone else",
		FirstSeen: first.FirstSeen, LastSeen: first.LastSeen, SeenCount: 1,
	})

	page := pendingPage(t, f.teamQueue(t, "?limit=1"))
	if page.NextCursor == nil {
		t.Fatal("one of two senders came back with no cursor to the other")
	}
	if rec := f.teamQueue(t, "?limit=1&cursor="+url.QueryEscape(*page.NextCursor)); rec.Code != http.StatusOK {
		t.Fatalf("the next page = %d: %s", rec.Code, rec.Body)
	}

	asked := f.store.senders.teamAsked
	if len(asked) != 2 {
		t.Fatalf("the queue was asked %d times, want 2", len(asked))
	}
	if asked[0].UseCursor || asked[0].PageSize != 2 {
		t.Errorf("the first page asked %+v, want no cursor and one row past the limit", asked[0])
	}
	next := asked[1]
	if !next.UseCursor || !next.AfterFirstSeen.Equal(first.FirstSeen) ||
		next.AfterChannelID != first.ChannelID || next.AfterRef != first.SenderRef {
		t.Errorf("the next page asked after %v / %s / %q, want %v / %s / %q",
			next.AfterFirstSeen, next.AfterChannelID, next.AfterRef,
			first.FirstSeen, first.ChannelID, first.SenderRef)
	}
}

func TestTheTeamQueueRefusesACursorItDidNotIssue(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	if rec := f.teamQueue(t, "?cursor=not-a-cursor"); rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
	if len(f.store.senders.teamAsked) != 0 {
		t.Error("the queue was read with a cursor that would not decode")
	}
}

// Strangers' names go only to those who may read a channel's queue.
func TestTheTeamQueueNeedsChannelRead(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	f.authz.allowed = false
	if rec := f.teamQueue(t, ""); rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", rec.Code)
	}
	if len(f.authz.asked) == 0 || f.authz.asked[0] != "channel:read" {
		t.Errorf("the guard was asked %v, want channel:read first", f.authz.asked)
	}
	if len(f.store.senders.teamAsked) != 0 {
		t.Error("the queue was read for a caller refused it")
	}
}

func TestAnEmptyTeamQueueIsAnEmptyArray(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	f.store.senders.pending = nil
	if body := f.teamQueue(t, "").Body.String(); !strings.Contains(body, `"items":[]`) {
		t.Errorf("body = %s, want an empty items array", body)
	}
}

func TestAFailedTeamQueueIsA500ThatLeaksNothing(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	f.store.senders.pendingErr = errAny
	rec := f.teamQueue(t, "")
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "reset by peer") {
		t.Errorf("status %d %q, want a 500 that says nothing", rec.Code, rec.Body)
	}
}

func TestApprovingASenderWhoWasToldTheyWereWaitingKicksTheAdmittedNotice(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	f.store.senders.admitted = 9

	if rec := f.approveUser(t, "U01ABC", f.userID); rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204: %s", rec.Code, rec.Body)
	}
	if len(f.store.kicked) != 1 || f.store.kicked[0] != 9 {
		t.Errorf("kicked %v, want notice 9", f.store.kicked)
	}
}

func TestApprovingWritesNoKickWhenNoNoticeWasWritten(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	if rec := f.approveUser(t, "U01ABC", f.userID); rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	if len(f.store.kicked) != 0 {
		t.Errorf("kicked %v, want nothing", f.store.kicked)
	}
}

// The approval is the person's decision and it is written: a notice that
// cannot be kicked is only late, since the sweep sends it.
func TestAFailedKickDoesNotUndoAnApproval(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	f.store.senders.admitted = 9
	f.store.kickErr = errAny

	if rec := f.approveUser(t, "U01ABC", f.userID); rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204 even though the kick failed", rec.Code)
	}
	if len(f.store.senders.approvals) != 1 {
		t.Errorf("made %d approvals, want 1", len(f.store.senders.approvals))
	}
}

// Whether a move carries someone's own conversations is the store's to
// decide, in the transaction; it asks whether the caller may read every
// conversation in the team only then, by their role and not by who they
// move the sender to, and a refusal is a 403 that says who may.
func TestAMoveCarriesOwnConversationsOnlyForWhoMayReadThem(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		role string
		self bool
		want int
	}{
		"an approver":                      {"approver", false, http.StatusForbidden},
		"an approver moving to themselves": {"approver", true, http.StatusForbidden},
		"an admin":                         {"admin", false, http.StatusNoContent},
		"an admin moving to themselves":    {"admin", true, http.StatusNoContent},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newSenderFixture(t)
			f.caller = memberOf(f.teamID, tc.role)
			f.authz = &fakeAuthz{holds: append(shippedRoles[tc.role], "sender:approve")}
			f.store.senders.private = true
			to := f.userID
			if tc.self {
				to = f.caller.ID
			}
			f.store.senders.members[to] = "member"
			rec := f.approveUser(t, "U01ABC", to)
			if rec.Code != tc.want {
				t.Fatalf("approve = %d %s, want %d", rec.Code, rec.Body, tc.want)
			}
			if written := len(f.store.senders.approvals); (tc.want == http.StatusNoContent) != (written == 1) {
				t.Errorf("%d approvals written; want one only when allowed", written)
			}
			if tc.want == http.StatusForbidden && (!strings.Contains(rec.Body.String(), map[bool]string{false: "own conversations", true: "as yourself"}[tc.self]) ||
				!strings.Contains(rec.Body.String(), "session:read_all")) {
				t.Errorf("the refusal says %q; want why, and who may", rec.Body)
			}
		})
	}

	t.Run("nothing private asks nothing", func(t *testing.T) {
		t.Parallel()

		f := newSenderFixture(t)
		f.store.senders.members[f.userID] = "member"
		if rec := f.approveUser(t, "U01ABC", f.userID); rec.Code != http.StatusNoContent {
			t.Fatalf("approve = %d %s", rec.Code, rec.Body)
		}
		if slices.Contains(f.authz.asked, "session:read_all") {
			t.Error("asked session:read_all of a move that carries nothing private")
		}
	})
	t.Run("the caller's reach cannot be read", func(t *testing.T) {
		t.Parallel()

		f := newSenderFixture(t)
		f.caller = memberOf(f.teamID, "admin")
		f.authz = &fakeAuthz{holds: append(shippedRoles["admin"], "sender:approve"), err: errors.New("connection reset")}
		f.authz.failFrom = len(shippedRoles["member"]) + 2
		f.store.senders.private = true
		f.store.senders.members[f.userID] = "member"
		rec := f.approveUser(t, "U01ABC", f.userID)
		if rec.Code != http.StatusInternalServerError || len(f.store.senders.approvals) != 0 {
			t.Errorf("approve = %d with %d approvals; want 500 and nothing written", rec.Code, len(f.store.senders.approvals))
		}
		if last := f.authz.asked[len(f.authz.asked)-1]; last != "session:read_all" {
			t.Errorf("failed at %q; want the session:read_all question", last)
		}
	})
}

// A move or removal whose channel or new user was deleted while it was
// decided is the 409 of a binding that changed: look again.
func TestAChangeWhoseUserWentIsAConflict(t *testing.T) {
	t.Parallel()

	f := newSenderFixture(t)
	f.store.senders.approveErr = store.ErrGone
	if rec := f.approveUser(t, "U01ABC", f.userID); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "look again") {
		t.Errorf("approve = %d %q; want 409, look again", rec.Code, rec.Body)
	}
	f.store.senders.removeErr = store.ErrGone
	if rec := f.do(t, http.MethodDelete, f.base()+"?ref=U01ABC", ""); rec.Code != http.StatusConflict {
		t.Errorf("remove = %d %q; want 409", rec.Code, rec.Body)
	}
}

// A move the store refuses for a name the new user already has is a 409
// that names it, not a 500; so is one as someone new.
func TestAMoveThatWouldClashSaysWhichName(t *testing.T) {
	t.Parallel()

	for name, body := range map[string]func(f *senderFixture) string{
		"to a member":    func(f *senderFixture) string { return `{"sender_ref":"U01ABC","user_id":"` + f.userID.String() + `"}` },
		"as someone new": func(*senderFixture) string { return `{"sender_ref":"U01ABC","new":{"role":"guest"}}` },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newSenderFixture(t)
			f.store.senders.approveErr = &store.NameClash{Names: []string{`schedule "Daily tower walk check-in"`}}
			rec := f.approve(t, body(f))
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `schedule "Daily tower walk check-in"`) {
				t.Errorf("approve = %d %q; want 409 naming the schedule", rec.Code, rec.Body)
			}
		})
	}
}

// Approving a sender as someone new finds their own channel user again
// when they are still in the team, with the role they have; the caller must
// cover that role too, or an approver could hand an admin's sender back as
// a "guest" that is still an admin.
func TestApprovingAsNewAKeptRoleIsCovered(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		caller, kept string
		keptErr      error
		want         int
	}{
		"an approver, a kept admin":  {"approver", "admin", nil, http.StatusForbidden},
		"an admin, a kept admin":     {"admin", "admin", nil, http.StatusNoContent},
		"an approver, nobody kept":   {"approver", "", nil, http.StatusNoContent},
		"an approver, the same role": {"approver", "guest", nil, http.StatusNoContent},
		"the role cannot be read":    {"approver", "", errors.New("connection reset"), http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newSenderFixture(t)
			f.caller = memberOf(f.teamID, tc.caller)
			f.authz = &fakeAuthz{holds: append(shippedRoles[tc.caller], "sender:approve")}
			f.store.senders.keptRole, f.store.senders.keptRoleErr = tc.kept, tc.keptErr
			rec := f.approve(t, `{"sender_ref":"U01ABC","new":{"role":"guest"}}`)
			if rec.Code != tc.want {
				t.Fatalf("approve = %d %s, want %d", rec.Code, rec.Body, tc.want)
			}
			if written := len(f.store.senders.newApprovals); (tc.want == http.StatusNoContent) != (written == 1) {
				t.Errorf("%d approvals written; want one only when allowed", written)
			}
		})
	}
}

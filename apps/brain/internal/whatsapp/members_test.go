package whatsapp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/types"

	gwa "github.com/LaplacianAI/openarity/apps/brain/internal/gateway/whatsapp"
	"github.com/LaplacianAI/openarity/apps/brain/internal/mention"
)

// A group by LID is keyed by LID alone: a phone number the model was never
// shown finds nobody, so a handle cannot ask whose number it is. A group by
// phone is keyed by the number it sends at and the LID the model was shown.
// The account itself is no member to tag.
func TestAGroupsMembersAreKeyedByWhatTheModelWasShown(t *testing.T) {
	selfLID := types.NewJID("88888888888888", types.HiddenUserServer)
	self := types.GroupParticipant{JID: selfLID, LID: selfLID, PhoneNumber: types.NewJID("919000000001", types.DefaultUserServer)}

	byLID := groupOf(false)
	byLID.Participants = append(byLID.Participants, self)
	m := membersOf(byLID, time.Time{}, "919000000001", selfLID.User)
	if _, ok := m.by[dPN.User]; ok {
		t.Error("a group by LID is keyed by a phone number")
	}
	if j := m.by[dLID.User]; j != dLID {
		t.Errorf("a LID reaches %v, want the member's LID", j)
	}
	if _, ok := m.by[self.LID.User]; ok {
		t.Error("the account itself is a member to tag")
	}

	unknownLID := membersOf(byLID, time.Time{}, "919000000001")
	if _, ok := unknownLID.by[self.LID.User]; ok {
		t.Error("the account, its LID not known, is a member to tag by its number")
	}

	byPhone := membersOf(groupOf(true), time.Time{})
	if byPhone.by[dLID.User] != dPN || byPhone.by[dPN.User] != dPN {
		t.Errorf("a group by phone: LID → %v, number → %v; want both the number", byPhone.by[dLID.User], byPhone.by[dPN.User])
	}
}

// tag mentions the part's own people and each member a handle names, each
// once and at most mention.KeptMax in all, written as the address the
// mention carries; a member past the cap stays as the model wrote them.
func TestTagMentionsEachMemberOnceWithinTheCap(t *testing.T) {
	byLID := membersOf(groupOf(false), time.Time{}).by
	byPhone := membersOf(groupOf(true), time.Time{}).by
	for _, c := range []struct {
		name     string
		text     string
		own      []string
		by       map[string]types.JID
		wantText string
		want     []string
	}{
		{
			"by LID", "@55293492875486 @180204043514073 walk?", nil, byLID,
			"@55293492875486 @180204043514073 walk?",
			[]string{dLID.String(), kLID.String()},
		},
		{"by phone", "@55293492875486 walk?", nil, byPhone, "@919876500001 walk?", []string{dPN.String()}},
		{"a number in a group by LID", "@919876500001 walk?", nil, byLID, "@919876500001 walk?", nil},
		{
			"the notice, in a group by phone", "@55293492875486 you wait",
			[]string{dLID.String()},
			byPhone,
			"@919876500001 you wait",
			[]string{dPN.String()},
		},
		{
			"punctuation round each, in a group by phone", "*@55293492875486* (@55293492875486), @55293492875486's",
			nil, byPhone,
			"*@919876500001* (@919876500001), @919876500001's",
			[]string{dPN.String()},
		},
		{
			"both handles of one member, in a group by phone", "@55293492875486 @919876500001",
			nil, byPhone,
			"@919876500001 @919876500001",
			[]string{dPN.String()},
		},
		{
			"own and a handle of the same", "@55293492875486 hi",
			[]string{dLID.String()},
			byLID,
			"@55293492875486 hi",
			[]string{dLID.String()},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			text, got := tagMembers(gwa.Part{Text: c.text, Mentions: c.own}, gwa.Handles(c.text), c.by)
			if text != c.wantText || !slices.Equal(got, c.want) {
				t.Errorf("tag = %q %v; want %q %v", text, got, c.wantText, c.want)
			}
		})
	}

	t.Run("many nobody has, then a member", func(t *testing.T) {
		var text strings.Builder
		for i := range 40 {
			fmt.Fprintf(&text, "@7000000%04d ", i)
		}
		text.WriteString("@55293492875486")
		out, got := tagMembers(gwa.Part{Text: text.String()}, gwa.Handles(text.String()), byLID)
		if out != text.String() || !slices.Equal(got, []string{dLID.String()}) {
			t.Errorf("tagged %v, text changed %v; want the member alone and the text as is", got, out != text.String())
		}
	})
	t.Run("the cap, each member by both handles", func(t *testing.T) {
		g := &types.GroupInfo{}
		var text strings.Builder
		for i := range mention.KeptMax + 1 {
			lid := types.NewJID(fmt.Sprintf("5529349287%04d", i), types.HiddenUserServer)
			pn := types.NewJID(fmt.Sprintf("9198765%05d", i), types.DefaultUserServer)
			g.Participants = append(g.Participants, types.GroupParticipant{JID: pn, LID: lid, PhoneNumber: pn})
			fmt.Fprintf(&text, "@%s @%s ", lid.User, pn.User)
		}
		_, got := tagMembers(gwa.Part{Text: text.String()}, gwa.Handles(text.String()), membersOf(g, time.Time{}).by)
		if len(got) != mention.KeptMax || len(slices.Compact(slices.Sorted(slices.Values(got)))) != mention.KeptMax {
			t.Errorf("mentions %d (%v); want %d, one a member", len(got), got, mention.KeptMax)
		}
	})
	t.Run("the cap counts the part's own", func(t *testing.T) {
		g := &types.GroupInfo{}
		var text string
		for i := range mention.KeptMax + 1 {
			lid := types.NewJID(fmt.Sprintf("5529349287%04d", i), types.HiddenUserServer)
			pn := types.NewJID(fmt.Sprintf("9198765%05d", i), types.DefaultUserServer)
			g.Participants = append(g.Participants, types.GroupParticipant{JID: pn, LID: lid, PhoneNumber: pn})
			text += "@" + lid.User + " "
		}
		by := membersOf(g, time.Time{}).by
		first := types.NewJID("55293492870000", types.HiddenUserServer)
		out, got := tagMembers(gwa.Part{Text: text, Mentions: []string{"someone@s.whatsapp.net"}}, gwa.Handles(text), by)
		if len(got) != mention.KeptMax {
			t.Fatalf("mentions %d; want %d in all", len(got), mention.KeptMax)
		}
		if got[0] != "someone@s.whatsapp.net" {
			t.Errorf("the part's own mention came %v", got)
		}
		if !slices.Contains(got, by[first.User].String()) || out[:len("@919876500000")] != "@919876500000" {
			t.Errorf("the first member was not tagged and retagged: %q", out[:20])
		}
		last := fmt.Sprintf("@5529349287%04d", mention.KeptMax)
		if !slices.Contains(strings.Fields(out), last) {
			t.Errorf("the member past the cap was retagged though untagged: %q", out)
		}
	})
}

// A read that fails is not asked again for membersFailFor: meanwhile the
// members read last tag, unsaid, for up to membersStaleFor past membersFor.
// A read the caller gave up on, cancelled or out of its own time, is no
// failure; one that ran out of its own time, or
// answers with no group, is. A read has readFor, and is stamped when it ends.
func TestAGroupThatCannotBeReadIsAskedAboutSparingly(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	setup := func(t *testing.T) (*conn, *fakeClient) {
		t.Helper()
		f, ch, cli := connected(t)
		cli.groups = map[types.JID]*types.GroupInfo{walkers: groupOf(false)}
		return f.a.conn(ch), cli
	}
	clock := func(at time.Time) func() time.Time { return func() time.Time { return at } }
	ask := func(t *testing.T, c *conn, cli *fakeClient, at time.Time) groupRead {
		t.Helper()
		return c.groupMembers(t.Context(), cli, walkers, clock(at), membersReadFor)
	}
	rateLimited := errors.New("rate limited")

	t.Run("a failure waits", func(t *testing.T) {
		c, cli := setup(t)
		cli.groupErr = rateLimited
		if r := ask(t, c, cli, now); r.failed == nil || r.by != nil || r.old {
			t.Fatalf("a failed read with nothing known: %+v", r)
		}
		if r := ask(t, c, cli, now.Add(membersFailFor-time.Second)); r.failed != nil || r.by != nil || cli.groupAsks != 1 {
			t.Errorf("within %v of a failure: %+v, asked %d; want no members, unsaid, asked once", membersFailFor, r, cli.groupAsks)
		}
		cli.groupErr = nil
		if r := ask(t, c, cli, now.Add(membersFailFor)); r.failed != nil || r.old || r.by[dLID.User] != dLID || cli.groupAsks != 2 {
			t.Errorf("after the wait: %+v, asked %d", r, cli.groupAsks)
		}
	})
	t.Run("the last members, for a while", func(t *testing.T) {
		c, cli := setup(t)
		ask(t, c, cli, now)
		cli.groupErr = rateLimited
		if r := ask(t, c, cli, now.Add(membersFor)); r.failed == nil || !r.old || r.by[dLID.User] != dLID {
			t.Errorf("a failed read past %v: %+v; want it said, and the members read last", membersFor, r)
		}
		if r := ask(t, c, cli, now.Add(membersFor+time.Second)); r.failed != nil || !r.old || r.by[dLID.User] != dLID {
			t.Errorf("in the wait after: %+v; want the members read last, unsaid", r)
		}
		if r := ask(t, c, cli, now.Add(membersFor+membersStaleFor-time.Nanosecond)); r.by == nil {
			t.Error("members a moment short of their stale hour were not used")
		}
		if r := ask(t, c, cli, now.Add(membersFor+membersStaleFor)); r.by != nil || r.old {
			t.Errorf("members past their stale hour were used: %+v", r)
		}
	})
	t.Run("no group", func(t *testing.T) {
		c, cli := setup(t)
		cli.groups[walkers] = nil
		if r := ask(t, c, cli, now); r.failed == nil {
			t.Fatal("no group answered as members")
		}
		if by := c.groups.get(walkers).lastRead(now); by != nil {
			t.Errorf("no group kept as members %v", by)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		c, cli := setup(t)
		cli.groupErr = context.Canceled
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if r := c.groupMembers(ctx, cli, walkers, clock(now), membersReadFor); r.failed != nil || r.by != nil {
			t.Fatalf("a cancelled read: %+v; want nothing, unsaid", r)
		}
		cli.groupErr = nil
		if r := ask(t, c, cli, now.Add(time.Second)); r.by == nil || cli.groupAsks != 2 {
			t.Errorf("after a cancelled read: %+v, asked %d; want asked again at once", r, cli.groupAsks)
		}
	})
	t.Run("the caller out of its own time", func(t *testing.T) {
		c, cli := setup(t)
		cli.groupErr = context.DeadlineExceeded
		ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		defer cancel()
		if r := c.groupMembers(ctx, cli, walkers, clock(now), membersReadFor); r.failed != nil {
			t.Fatalf("a caller out of time: %+v; want no news of the group", r)
		}
		cli.groupErr = nil
		if r := ask(t, c, cli, now.Add(time.Second)); r.by == nil || cli.groupAsks != 2 {
			t.Errorf("after the caller ran out of time: %+v, asked %d; want asked again at once", r, cli.groupAsks)
		}
	})
	t.Run("a failure while another part read them", func(t *testing.T) {
		c, cli := setup(t)
		cli.groupErr = rateLimited
		cli.onGroup = func(context.Context) error {
			c.groups.put(walkers, membersOf(groupOf(false), now), now)
			return nil
		}
		r := ask(t, c, cli, now)
		if r.failed == nil || r.old || r.by[dLID.User] != dLID {
			t.Errorf("a failure while another part read them: %+v; want said, the fresh members, not old", r)
		}
	})
	t.Run("hung, cut at its own deadline", func(t *testing.T) {
		c, cli := setup(t)
		cli.onGroup = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
		began := time.Now()
		r := c.groupMembers(t.Context(), cli, walkers, clock(now), 50*time.Millisecond)
		if took := time.Since(began); took > 5*time.Second || !errors.Is(r.failed, context.DeadlineExceeded) {
			t.Fatalf("a hung read: %+v after %v; want it cut at its deadline and said", r, took)
		}
		cli.onGroup = nil
		if r := ask(t, c, cli, now.Add(time.Second)); r.by != nil || cli.groupAsks != 1 {
			t.Errorf("after a hung read: %+v, asked %d; want it waited out", r, cli.groupAsks)
		}
	})
	t.Run("a deadline of its own", func(t *testing.T) {
		c, cli := setup(t)
		began := time.Now()
		ask(t, c, cli, now)
		if cli.groupDeadline.IsZero() || cli.groupDeadline.After(began.Add(membersReadFor+time.Second)) {
			t.Errorf("the read's deadline is %v; want within %v", cli.groupDeadline, membersReadFor)
		}
	})
	slow := func(cli *fakeClient, at *time.Time, by time.Duration, err error) {
		cli.onGroup = func(context.Context) error { *at = at.Add(by); return err }
	}
	t.Run("a slow failure is stamped when it ends", func(t *testing.T) {
		c, cli := setup(t)
		at := now
		slow(cli, &at, membersFailFor+10*time.Second, rateLimited)
		tick := func() time.Time { return at }
		if r := c.groupMembers(t.Context(), cli, walkers, tick, membersReadFor); r.failed == nil {
			t.Fatal("the slow failed read was not said")
		}
		if c.groupMembers(t.Context(), cli, walkers, tick, membersReadFor); cli.groupAsks != 1 {
			t.Errorf("right after a slow failure, asked %d; want its wait still on", cli.groupAsks)
		}
	})
	t.Run("a slow read is stamped when it ends", func(t *testing.T) {
		c, cli := setup(t)
		at := now
		slow(cli, &at, 40*time.Second, nil)
		tick := func() time.Time { return at }
		c.groupMembers(t.Context(), cli, walkers, tick, membersReadFor)
		cli.onGroup = nil
		at = at.Add(membersFor - time.Second)
		if r := c.groupMembers(t.Context(), cli, walkers, tick, membersReadFor); r.by == nil || cli.groupAsks != 1 {
			t.Errorf("%v after a slow read ended: %+v, asked %d; want still fresh", membersFor-time.Second, r, cli.groupAsks)
		}
	})
	t.Run("a failure that ends past the stale hour", func(t *testing.T) {
		c, cli := setup(t)
		ask(t, c, cli, now)
		at := now.Add(membersFor + membersStaleFor - time.Second)
		slow(cli, &at, 2*time.Second, rateLimited)
		if r := c.groupMembers(t.Context(), cli, walkers, func() time.Time { return at }, membersReadFor); r.by != nil || r.old {
			t.Errorf("a failure ending past the stale hour: %+v; want nobody tagged", r)
		}
	})
	t.Run("another group's read keeps this one", func(t *testing.T) {
		c, cli := setup(t)
		other := types.NewJID("120363000000000001", types.GroupServer)
		cli.groups[other] = groupOf(false)
		ask(t, c, cli, now)
		cli.groupErr = rateLimited
		if r := c.groupMembers(t.Context(), cli, other, clock(now.Add(membersFor+time.Minute)), membersReadFor); r.failed == nil {
			t.Fatal("the other group answered")
		}
		if r := ask(t, c, cli, now.Add(membersFor+2*time.Minute)); r.by == nil {
			t.Error("this group's members went with the other's failure")
		}
	})
}

// A failure is marked on what the cache holds then, so members another part
// read while this one waited on WhatsApp are kept.
func TestAFailedReadKeepsMembersReadMeanwhile(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	var g groupCache
	g.put(walkers, membersOf(groupOf(false), now), now)
	m := g.fail(walkers, now)
	if !m.fresh(now) || !m.waiting(now) {
		t.Errorf("after a failure: fresh %v, waiting %v; want the members read meanwhile, and the wait", m.fresh(now), m.waiting(now))
	}
	if got := g.get(walkers); got.by == nil || got.failed != now {
		t.Errorf("kept %+v", got)
	}
}

// A group past its stale hour and its failure's wait is forgotten when
// another group is read; one within either is kept.
func TestGroupsPastUseAreForgotten(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	a := types.NewJID("120363000000000001", types.GroupServer)
	b := types.NewJID("120363000000000002", types.GroupServer)
	c := types.NewJID("120363000000000003", types.GroupServer)
	var g groupCache
	g.put(a, membersOf(groupOf(false), now), now)
	g.put(b, membersOf(groupOf(false), now), now)
	later := now.Add(membersFor + membersStaleFor + time.Minute)
	g.fail(b, later.Add(-time.Second))
	g.put(c, membersOf(groupOf(false), later), later)
	if _, ok := g.by[a]; ok {
		t.Error("a group past use was kept")
	}
	if _, ok := g.by[b]; !ok {
		t.Error("a group within its failure's wait was forgotten")
	}
}

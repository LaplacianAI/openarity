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
			"own and a handle of the same", "@55293492875486 hi",
			[]string{dLID.String()},
			byLID,
			"@55293492875486 hi",
			[]string{dLID.String()},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			text, got := tag(c.text, c.own, c.by)
			if text != c.wantText || !slices.Equal(got, c.want) {
				t.Errorf("tag = %q %v; want %q %v", text, got, c.wantText, c.want)
			}
		})
	}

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
		out, got := tag(text, []string{"someone@s.whatsapp.net"}, by)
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

// A read that fails is not asked again for membersFailFor, and the members
// read last are used meanwhile for up to membersStaleFor past membersFor;
// a read the caller gave up on, or that answers with no group, is not kept
// as one that worked.
func TestAGroupThatCannotBeReadIsAskedAboutSparingly(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	setup := func(t *testing.T) (*conn, *fakeClient) {
		t.Helper()
		f, ch, cli := connected(t)
		cli.groups = map[types.JID]*types.GroupInfo{walkers: groupOf(false)}
		return f.a.conn(ch), cli
	}
	ask := func(t *testing.T, c *conn, cli *fakeClient, at time.Time) (map[string]types.JID, error) {
		t.Helper()
		return c.members(t.Context(), cli, walkers, at)
	}

	t.Run("a failure waits", func(t *testing.T) {
		c, cli := setup(t)
		cli.groupErr = errors.New("rate limited")
		if _, err := ask(t, c, cli, now); err == nil {
			t.Fatal("a failed read with nothing known answered")
		}
		if _, err := ask(t, c, cli, now.Add(membersFailFor-time.Second)); err == nil || cli.groupAsks != 1 {
			t.Errorf("asked %d times within %v of a failure; want once, and still no members", cli.groupAsks, membersFailFor)
		}
		cli.groupErr = nil
		if by, err := ask(t, c, cli, now.Add(membersFailFor)); err != nil || by[dLID.User] != dLID || cli.groupAsks != 2 {
			t.Errorf("after the wait: %v, %v, asked %d", by, err, cli.groupAsks)
		}
	})
	t.Run("the last members, for a while", func(t *testing.T) {
		c, cli := setup(t)
		if _, err := ask(t, c, cli, now); err != nil {
			t.Fatal(err)
		}
		cli.groupErr = errors.New("rate limited")
		if by, err := ask(t, c, cli, now.Add(membersFor)); err != nil || by[dLID.User] != dLID {
			t.Errorf("a failed read past %v: %v, %v; want the members read last", membersFor, by, err)
		}
		if _, err := ask(t, c, cli, now.Add(membersFor+membersStaleFor)); err == nil {
			t.Error("members past their stale hour were used")
		}
	})
	t.Run("no group", func(t *testing.T) {
		c, cli := setup(t)
		cli.groups[walkers] = nil
		if _, err := ask(t, c, cli, now); err == nil {
			t.Fatal("no group answered as members")
		}
		if by, ok := c.groups[walkers].usable(now, true); ok {
			t.Errorf("no group kept as members %v", by)
		}
	})
	t.Run("given up on", func(t *testing.T) {
		c, cli := setup(t)
		cli.groupErr = context.Canceled
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := c.members(ctx, cli, walkers, now); err == nil {
			t.Fatal("a cancelled read answered")
		}
		cli.groupErr = nil
		if _, err := ask(t, c, cli, now.Add(time.Second)); err != nil || cli.groupAsks != 2 {
			t.Errorf("after a cancelled read: %v, asked %d; want asked again at once", err, cli.groupAsks)
		}
	})
	t.Run("another group's read keeps this one", func(t *testing.T) {
		c, cli := setup(t)
		other := types.NewJID("120363000000000001", types.GroupServer)
		cli.groups[other] = groupOf(false)
		if _, err := ask(t, c, cli, now); err != nil {
			t.Fatal(err)
		}
		cli.groupErr = errors.New("rate limited")
		if _, err := c.members(t.Context(), cli, other, now.Add(membersFor+time.Minute)); err == nil {
			t.Fatal("the other group answered")
		}
		if by, err := ask(t, c, cli, now.Add(membersFor+2*time.Minute)); err != nil || by == nil {
			t.Errorf("this group's members went with the other's failure: %v", err)
		}
	})
}

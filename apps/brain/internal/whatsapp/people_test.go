package whatsapp

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
	"go.mau.fi/whatsmeow/types"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// A group's member is the account they write as, their number where it is
// known, mentioned by the address the group knows them by, never the number
// while there is a LID; named as their messages name them, before what the
// phone's owner saved; and the account itself is not one.
func TestAGroupsPeopleAreWhoTheyWriteAs(t *testing.T) {
	t.Parallel()
	self := types.NewJID("919000000001", types.DefaultUserServer)
	loneLID := types.NewJID("77777777777777", types.HiddenUserServer)
	plainPN := types.NewJID("919800000009", types.DefaultUserServer)
	dir := people{
		contacts: map[types.JID]types.ContactInfo{
			dharshiniPN: {PushName: "Dharshini", FullName: "D from work"},
			dheekPN:     {FullName: "Dheek"},
		},
		lidOf: map[types.JID]types.JID{dheekPN: dheekLID},
	}
	info := &types.GroupInfo{Participants: []types.GroupParticipant{
		{JID: dharshiniLID, LID: dharshiniLID, PhoneNumber: dharshiniPN},
		{JID: dheekLID, LID: dheekLID},
		{JID: loneLID},
		{JID: plainPN},
		{JID: self, PhoneNumber: self},
		{},
	}}
	want := []gateway.ChatPerson{
		{Ref: dharshiniPN.String(), MentionRef: dharshiniLID.User, Name: "Dharshini", Named: true},
		{Ref: dheekPN.String(), MentionRef: dheekLID.User, Name: "Dheek", Named: true},
		{Ref: loneLID.String(), MentionRef: loneLID.User, Named: true},
		{Ref: plainPN.String(), MentionRef: plainPN.User, Named: true},
	}
	if got := peopleOf(t.Context(), dir, info, []string{self.User}); !slices.Equal(got, want) {
		t.Errorf("people = %+v\nwant %+v", got, want)
	}
	dir.lidErr, dir.contactErr = errors.New("locked"), errors.New("locked")
	if got := peopleOf(t.Context(), dir, info, []string{self.User}); len(got) != 4 || got[1].Ref != dheekLID.String() || got[1].Name != "" {
		t.Errorf("with the device unread, people = %+v; want them by LID, unnamed", got)
	}
}

func TestAGroupOfANumberNotHeldIsNotRead(t *testing.T) {
	t.Parallel()
	a := &Accounts{conns: map[uuid.UUID]*conn{}}
	if _, err := a.People(t.Context(), db.ClaimChatReadRow{ChannelID: uuid.New()}); !errors.Is(err, errNotHeld) {
		t.Errorf("People = %v, want it said that the number is not held", err)
	}
	if _, err := a.Person(t.Context(), db.ClaimChatReadRow{}, "x"); !errors.Is(err, gateway.ErrCannot) {
		t.Errorf("Person = %v", err)
	}
	if _, err := a.ChatName(t.Context(), db.ClaimChatReadRow{}); !errors.Is(err, gateway.ErrCannot) {
		t.Errorf("ChatName = %v, want People's to be the group's name", err)
	}
}

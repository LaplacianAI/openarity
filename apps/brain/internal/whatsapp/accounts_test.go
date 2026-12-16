package whatsapp

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"go.mau.fi/whatsmeow/types"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// linkedJID is a linked device's own address: the number, and which of its
// devices this is, as whatsmeow keeps it.
var linkedJID = types.NewADJID("919000000001", 0, 12)

func TestAChannelLeasedWithALinkedDeviceConnects(t *testing.T) {
	f := newFixture(t, newDevices(linkedJID))
	ch := uuid.New()
	f.store.rows = []db.LeaseWhatsAppAccountsRow{row(ch, &linkedJID)}
	f.a.lease(t.Context())

	if got := f.a.Held(); len(got) != 1 || got[0] != ch {
		t.Fatalf("Held = %v; want the channel leased", got)
	}
	if c := f.client(t, 0); c.connects != 1 || c.dev.ID.String() != linkedJID.String() {
		t.Fatalf("connected %d times as %v; want once, as the linked device", c.connects, c.dev.ID)
	}
}

// A role that restarts, as every deploy makes it, finds the device the
// account names by its number and connects it: the number stays linked, and
// the sweep for orphans, which runs while it holds it, leaves it alone.
func TestARestartedRoleKeepsTheNumberLinked(t *testing.T) {
	f := newFixture(t, newDevices(linkedJID))
	ch := uuid.New()
	f.store.rows = []db.LeaseWhatsAppAccountsRow{row(ch, &linkedJID)}
	f.store.jids = []string{linkedJID.String()}
	f.a.lease(t.Context())
	f.a.letGoOrphans(t.Context())
	f.a.letGoOrphans(t.Context())

	if s := f.store.snapshot(); len(s.unpaired) != 0 {
		t.Fatalf("unpaired %+v; a restart must not unlink the number", s.unpaired)
	}
	if len(f.devices.deleted) != 0 || f.client(t, 0).logouts != 0 {
		t.Fatalf("deleted %v, logged out %d times; want the linked device kept", f.devices.deleted, f.client(t, 0).logouts)
	}
	if c := f.client(t, 0); c.connects != 1 || c.dev.ID.String() != linkedJID.String() {
		t.Fatalf("connected %d times as %v; want once, as the linked device", c.connects, c.dev.ID)
	}
}

// A lease the store no longer gives is a channel another role holds, or one
// deleted: its connection goes at once, the device left linked for whoever
// holds it now.
func TestAChannelNoLongerLeasedIsDisconnected(t *testing.T) {
	f := newFixture(t, newDevices(linkedJID))
	ch := uuid.New()
	f.store.rows = []db.LeaseWhatsAppAccountsRow{row(ch, &linkedJID)}
	f.a.lease(t.Context())
	f.store.rows = nil
	f.a.lease(t.Context())

	if len(f.a.Held()) != 0 || f.client(t, 0).discos == 0 {
		t.Fatalf("held %v, disconnects %d; want none held and the connection let go", f.a.Held(), f.client(t, 0).discos)
	}
	if len(f.devices.deleted) != 0 {
		t.Error("a device was deleted for a lease lost; another role may hold it now")
	}
}

// Holding on without a lease is two connections fighting once another role
// takes the channel over.
func TestALeaseThatCannotBeRenewedLetsEveryConnectionGo(t *testing.T) {
	f := newFixture(t, newDevices(linkedJID))
	f.store.rows = []db.LeaseWhatsAppAccountsRow{row(uuid.New(), &linkedJID)}
	f.a.lease(t.Context())
	f.store.leaseErr = errors.New("connection reset")
	f.a.lease(t.Context())

	if len(f.a.Held()) != 0 || f.client(t, 0).discos == 0 {
		t.Fatal("a connection was kept with no lease behind it")
	}
}

func TestADeviceWhoseKeysAreGoneIsUnpairedWithWhy(t *testing.T) {
	f := newFixture(t, newDevices())
	ch := uuid.New()
	f.store.rows = []db.LeaseWhatsAppAccountsRow{row(ch, &linkedJID)}
	f.a.lease(t.Context())

	s := f.store.snapshot()
	if len(s.unpaired) != 1 || s.unpaired[0].ChannelID != ch || !strings.Contains(*s.unpaired[0].Error, "Pair the number again") {
		t.Fatalf("unpaired %+v; want the channel unpaired, saying to pair again", s.unpaired)
	}
	if f.madeClients() != 0 {
		t.Error("a client was made for a device that is not there")
	}
}

// A device no account names is let go: logged out, so the phone stops
// listing it, and its keys deleted. Only at the second look, so one another
// role is a moment from naming is not taken for an orphan; and never one
// this process holds.
func TestADeviceNoAccountNamesIsLetGoAtTheSecondLook(t *testing.T) {
	orphan := types.NewADJID("919000000099", 0, 4)
	named := types.NewADJID("919000000002", 0, 7)
	f := newFixture(t, newDevices(orphan, named, linkedJID))
	f.store.jids = []string{named.String()}
	f.store.rows = []db.LeaseWhatsAppAccountsRow{row(uuid.New(), &linkedJID)}
	f.a.lease(t.Context())

	f.a.letGoOrphans(t.Context())
	if len(f.devices.deleted) != 0 {
		t.Fatalf("deleted %v at the first look", f.devices.deleted)
	}
	f.a.letGoOrphans(t.Context())
	if !slices.Equal(f.devices.deleted, []string{orphan.String()}) {
		t.Fatalf("deleted %v; want the orphan alone", f.devices.deleted)
	}
	if c := f.client(t, f.madeClients()-1); c.logouts != 1 {
		t.Errorf("the orphan was logged out %d times; want once", c.logouts)
	}
	// Logging out deleted its keys; deleting them again is no failure to log.
	if strings.Contains(f.logText(), "ERROR") {
		t.Errorf("logged an error letting the orphan go:\n%s", f.logText())
	}
}

func TestStoppingReleasesTheLeases(t *testing.T) {
	f := newFixture(t, newDevices(linkedJID))
	f.store.rows = []db.LeaseWhatsAppAccountsRow{row(uuid.New(), &linkedJID)}
	ctx, cancel := contextWithCancel(t)
	done := make(chan error, 1)
	go func() { done <- f.a.Run(ctx, func(context.Context) (int, error) { return 0, nil }) }()
	eventually(t, "the lease taken", func() bool { return len(f.a.Held()) == 1 })
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run = %v", err)
	}
	if s := f.store.snapshot(); !slices.Equal(s.released, []string{"test/1"}) || len(f.a.Held()) != 0 {
		t.Fatalf("released %v, held %v; want this holder's leases let go", s.released, f.a.Held())
	}
}

// sameNumber is a second device of linkedJID's number: a phone links up to
// four, and two channels may link one number, each its own device.
var sameNumber = types.NewADJID("919000000001", 0, 13)

func TestTwoChannelsOnOneNumberEachConnectAsTheirOwnDevice(t *testing.T) {
	f := newFixture(t, newDevices(linkedJID, sameNumber))
	a, b := uuid.New(), uuid.New()
	f.store.rows = []db.LeaseWhatsAppAccountsRow{row(a, &linkedJID), row(b, &sameNumber)}
	f.a.lease(t.Context())

	got := map[string]bool{}
	for i := range f.madeClients() {
		got[f.client(t, i).dev.ID.String()] = true
	}
	if len(got) != 2 || !got[linkedJID.String()] || !got[sameNumber.String()] {
		t.Fatalf("connected as %v; want each channel as its own device", got)
	}
	if s := f.store.snapshot(); len(s.unpaired) != 0 {
		t.Errorf("unpaired %+v", s.unpaired)
	}
}

// An account from before names only the number. With one device of it, that
// is its device; with two, which is its own cannot be told, and it is
// unpaired saying so, with no keys deleted.
func TestAnAccountNamingOnlyTheNumberIsMatchedOnlyWhenItCanBe(t *testing.T) {
	f := newFixture(t, newDevices(linkedJID))
	f.store.rows = []db.LeaseWhatsAppAccountsRow{legacyRow(uuid.New(), linkedJID)}
	f.a.lease(t.Context())
	if c := f.client(t, 0); c.connects != 1 || c.dev.ID.String() != linkedJID.String() {
		t.Fatalf("connected %d times as %v; want the number's one device", c.connects, c.dev.ID)
	}

	f = newFixture(t, newDevices(linkedJID, sameNumber))
	ch := uuid.New()
	f.store.rows = []db.LeaseWhatsAppAccountsRow{legacyRow(ch, linkedJID)}
	f.a.lease(t.Context())
	s := f.store.snapshot()
	if len(s.unpaired) != 1 || s.unpaired[0].ChannelID != ch || !strings.Contains(*s.unpaired[0].Error, "Pair this channel again") {
		t.Fatalf("unpaired %+v; want the channel unpaired, saying to pair it again", s.unpaired)
	}
	if f.madeClients() != 0 || len(f.devices.deleted) != 0 {
		t.Errorf("made %d clients, deleted %v; want neither device touched", f.madeClients(), f.devices.deleted)
	}
}

// A device is known by its own address: another device of the same number
// that no account names is an orphan like any other. An account from before
// keeps every device of its number until it is paired again.
func TestTheSweepTellsANumbersDevicesApart(t *testing.T) {
	f := newFixture(t, newDevices(linkedJID, sameNumber))
	f.store.jids = []string{linkedJID.String()}
	f.a.letGoOrphans(t.Context())
	f.a.letGoOrphans(t.Context())
	if !slices.Equal(f.devices.deleted, []string{sameNumber.String()}) {
		t.Fatalf("deleted %v; want the device no account names", f.devices.deleted)
	}

	f = newFixture(t, newDevices(linkedJID, sameNumber))
	f.store.jids = []string{linkedJID.ToNonAD().String()}
	f.a.letGoOrphans(t.Context())
	f.a.letGoOrphans(t.Context())
	if len(f.devices.deleted) != 0 {
		t.Fatalf("deleted %v; an account naming the number keeps its devices", f.devices.deleted)
	}
}

// A number whose channel has no bot is not leased, and that is said: once
// while it stays so, not on every renewal, and again if it breaks again.
func TestANumberWithoutABotIsReportedOnce(t *testing.T) {
	f := newFixture(t, newDevices(linkedJID))
	ch := uuid.New()
	f.store.botless = []uuid.UUID{ch}
	f.a.lease(t.Context())
	f.a.lease(t.Context())

	if n := strings.Count(f.log.String(), "has no bot"); n != 1 {
		t.Errorf("reported %d times; want once:\n%s", n, f.log.String())
	}
	if !strings.Contains(f.log.String(), ch.String()) {
		t.Errorf("the report does not name the channel %s", ch)
	}

	// Fixed, then broken once more: said again.
	f.store.mu.Lock()
	f.store.botless = nil
	f.store.mu.Unlock()
	f.a.lease(t.Context())
	f.store.mu.Lock()
	f.store.botless = []uuid.UUID{ch}
	f.store.mu.Unlock()
	f.a.lease(t.Context())
	if n := strings.Count(f.log.String(), "has no bot"); n != 2 {
		t.Errorf("reported %d times after it broke again; want twice", n)
	}
}

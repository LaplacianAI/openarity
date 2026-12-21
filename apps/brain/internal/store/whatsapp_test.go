package store

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// waChannel is a live team's WhatsApp channel, with its account row.
func waChannel(t *testing.T, s *Store) db.Channel {
	t.Helper()
	team := mustCreate(t, s, "wa "+uuid.NewString()[:8])
	ch := mustCreateChannel(t, s, team.ID, "whatsapp", "number")
	if err := s.EnsureWhatsAppAccounts(t.Context()); err != nil {
		t.Fatalf("EnsureWhatsAppAccounts: %v", err)
	}
	return ch
}

// leased is the channels of want that holder's lease returned, since other
// tests' accounts share the table.
func leased(t *testing.T, s *Store, holder string, stale float64, want ...uuid.UUID) map[uuid.UUID]db.LeaseWhatsAppAccountsRow {
	t.Helper()
	rows, err := s.LeaseWhatsAppAccounts(t.Context(), db.LeaseWhatsAppAccountsParams{Holder: holder, StaleSeconds: stale})
	if err != nil {
		t.Fatalf("LeaseWhatsAppAccounts: %v", err)
	}
	mine := map[uuid.UUID]bool{}
	for _, id := range want {
		mine[id] = true
	}
	got := map[uuid.UUID]db.LeaseWhatsAppAccountsRow{}
	for _, r := range rows {
		if mine[r.ChannelID] {
			got[r.ChannelID] = r
		}
	}
	return got
}

func TestOnlyAWhatsAppChannelHasAnAccount(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	team := mustCreate(t, s, "wa-only")
	tg := mustCreateChannel(t, s, team.ID, "telegram", "bot")
	wa := waChannel(t, s)
	if err := s.EnsureWhatsAppAccounts(t.Context()); err != nil { // twice changes nothing
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT count(*) FROM whatsapp_accounts WHERE channel_id = '`+tg.ID.String()+`'`); n != 0 {
		t.Error("a Telegram channel has a WhatsApp account")
	}
	if n := count(t, s, `SELECT count(*) FROM whatsapp_accounts WHERE channel_id = '`+wa.ID.String()+`'`); n != 1 {
		t.Errorf("the WhatsApp channel has %d accounts; want one", n)
	}
}

// A lease held and renewed is not another's; one whose holder stopped
// renewing is taken over.
func TestALeaseIsOnesUntilItGoesStale(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	ch := waChannel(t, s)

	if got := leased(t, s, "a", 60, ch.ID); len(got) != 1 {
		t.Fatalf("a took %d; want the channel", len(got))
	}
	if got := leased(t, s, "b", 60, ch.ID); len(got) != 0 {
		t.Fatal("b took a lease a holds and renews")
	}
	if got := leased(t, s, "a", 60, ch.ID); len(got) != 1 {
		t.Fatal("a could not renew its own lease")
	}
	if _, err := s.pool.Exec(t.Context(), `UPDATE whatsapp_accounts SET heartbeat_at = now() - interval '2 minutes' WHERE channel_id = $1`, ch.ID); err != nil {
		t.Fatal(err)
	}
	if got := leased(t, s, "b", 60, ch.ID); len(got) != 1 {
		t.Fatal("b did not take over a stale lease")
	}
	if got := leased(t, s, "a", 60, ch.ID); len(got) != 0 {
		t.Fatal("a still renews a lease b took over")
	}
}

// Two roles leasing at once: each channel goes to exactly one.
func TestTwoRolesAtOnceNeverHoldOneChannel(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	var ids []uuid.UUID
	for range 8 {
		ids = append(ids, waChannel(t, s).ID)
	}
	var mu sync.Mutex
	holders := map[uuid.UUID][]string{}
	var wg sync.WaitGroup
	for _, h := range []string{"a", "b", "c"} {
		wg.Go(func() {
			got := leased(t, s, h, 60, ids...)
			mu.Lock()
			defer mu.Unlock()
			for id := range got {
				holders[id] = append(holders[id], h)
			}
		})
	}
	wg.Wait()
	for _, id := range ids {
		if len(holders[id]) != 1 {
			t.Errorf("channel %s held by %v; want exactly one", id, holders[id])
		}
	}
}

func TestADeletedTeamsAccountIsNotLeased(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	ch := waChannel(t, s)
	softDelete(t, s, ch.TeamID)
	if got := leased(t, s, "a", 60, ch.ID); len(got) != 0 {
		t.Fatal("a deleted team's channel was leased")
	}
}

func TestReleasingLetsAnotherTakeAtOnce(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	ch := waChannel(t, s)
	holder := "rel-" + uuid.NewString()
	leased(t, s, holder, 60, ch.ID)
	if err := s.ReleaseWhatsAppAccounts(t.Context(), holder); err != nil {
		t.Fatal(err)
	}
	if got := leased(t, s, "other", 60, ch.ID); len(got) != 1 {
		t.Fatal("a released lease was not free to take")
	}
}

// Only the holder writes the pairing; a request it has taken stays taken,
// and linking records the number and clears what pairing showed.
func TestPairingIsWrittenByItsHolderAlone(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	ch := waChannel(t, s)
	leased(t, s, "a", 60, ch.ID)
	if _, err := s.pool.Exec(t.Context(), `UPDATE whatsapp_accounts SET pair_seq = 3, pair_method = 'qr' WHERE channel_id = $1`, ch.ID); err != nil {
		t.Fatal(err)
	}

	qr := "2@code"
	if n, err := s.SetWhatsAppPairing(t.Context(), db.SetWhatsAppPairingParams{ChannelID: ch.ID, Holder: "b", Seq: 3, Qr: &qr}); err != nil || n != 0 {
		t.Fatalf("another role's write = %d, %v; want nothing written", n, err)
	}
	if n, err := s.SetWhatsAppPairing(t.Context(), db.SetWhatsAppPairingParams{ChannelID: ch.ID, Holder: "a", Seq: 3, Qr: &qr}); err != nil || n != 1 {
		t.Fatalf("the holder's write = %d, %v", n, err)
	}
	if n, _ := s.SetWhatsAppPairing(t.Context(), db.SetWhatsAppPairingParams{ChannelID: ch.ID, Holder: "a", Seq: 1}); n != 1 {
		t.Fatal("a later write of the same pairing was refused")
	}
	r := leased(t, s, "a", 60, ch.ID)[ch.ID]
	if r.PairSeen != 3 {
		t.Errorf("pair_seen = %d; want 3, never moved back", r.PairSeen)
	}

	jid, phone := "919000000001@s.whatsapp.net", "919000000001"
	if n, err := s.SetWhatsAppLinked(t.Context(), db.SetWhatsAppLinkedParams{ChannelID: ch.ID, Holder: "a", Jid: &jid, Phone: &phone}); err != nil || n != 1 {
		t.Fatalf("SetWhatsAppLinked = %d, %v", n, err)
	}
	var state string
	var leftQR *string
	if err := s.pool.QueryRow(t.Context(), `SELECT state, pair_qr FROM whatsapp_accounts WHERE channel_id = $1`, ch.ID).Scan(&state, &leftQR); err != nil {
		t.Fatal(err)
	}
	if state != "connected" || leftQR != nil {
		t.Errorf("state %q, QR %v; want connected and the QR cleared", state, leftQR)
	}
	jids, err := s.ListWhatsAppJIDs(t.Context())
	if err != nil || !containsString(jids, jid) {
		t.Errorf("ListWhatsAppJIDs = %v, %v; want the linked device named", jids, err)
	}
}

// The table refuses what no code should write: a connected account with no
// device, and a code pairing with no number to give the code for.
func TestAnAccountsRulesAreTheTables(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	ch := waChannel(t, s)
	for name, q := range map[string]string{
		"connected, no device": `UPDATE whatsapp_accounts SET state = 'connected' WHERE channel_id = $1`,
		"a code, no number":    `UPDATE whatsapp_accounts SET pair_method = 'code' WHERE channel_id = $1`,
		"an unknown state":     `UPDATE whatsapp_accounts SET state = 'linked' WHERE channel_id = $1`,
	} {
		if _, err := s.pool.Exec(t.Context(), q, ch.ID); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestAPartSentIsRememberedOnce(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	ch := waChannel(t, s)
	_, err := s.WhatsAppPartSent(t.Context(), db.WhatsAppPartSentParams{ChannelID: ch.ID, PartID: "run:0"})
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("an unsent part = %v; want no row", err)
	}
	for _, id := range []string{"M1", "M2"} {
		if err := s.RecordWhatsAppPart(t.Context(), db.RecordWhatsAppPartParams{ChannelID: ch.ID, PartID: "run:0", MessageID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.WhatsAppPartSent(t.Context(), db.WhatsAppPartSentParams{ChannelID: ch.ID, PartID: "run:0"}); err != nil || got != "M1" {
		t.Fatalf("WhatsAppPartSent = %q, %v; want the first send kept", got, err)
	}
	if _, err := s.pool.Exec(t.Context(), `UPDATE whatsapp_sent SET sent_at = now() - interval '2 days' WHERE channel_id = $1`, ch.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.PruneWhatsAppSent(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WhatsAppPartSent(t.Context(), db.WhatsAppPartSentParams{ChannelID: ch.ID, PartID: "run:0"}); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a part sent two days ago is still kept: %v", err)
	}
}

// A poll's part is found by the message it was sent as, and kept 30 days,
// since a vote comes long after; a text part is not found that way.
func TestAPollsPartIsFoundByItsMessageForThirtyDays(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	ch := waChannel(t, s)
	for _, p := range []db.RecordWhatsAppPartParams{
		{ChannelID: ch.ID, PartID: "run:7:poll", MessageID: "P1", Poll: true},
		{ChannelID: ch.ID, PartID: "run:7:0", MessageID: "T1"},
	} {
		if err := s.RecordWhatsAppPart(t.Context(), p); err != nil {
			t.Fatal(err)
		}
	}
	find := func(msg string) (string, error) {
		return s.WhatsAppPollPart(t.Context(), db.WhatsAppPollPartParams{ChannelID: ch.ID, MessageID: msg})
	}
	if part, err := find("P1"); err != nil || part != "run:7:poll" {
		t.Fatalf("WhatsAppPollPart(P1) = %q, %v; want the poll's part", part, err)
	}
	if _, err := find("T1"); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a text part was found as a poll: %v", err)
	}
	age := func(d string) {
		t.Helper()
		if _, err := s.pool.Exec(t.Context(), `UPDATE whatsapp_sent SET sent_at = now() - $2::interval WHERE channel_id = $1`, ch.ID, d); err != nil {
			t.Fatal(err)
		}
		if err := s.PruneWhatsAppSent(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	age("29 days")
	if _, err := find("P1"); err != nil {
		t.Errorf("a poll 29 days old was pruned: %v", err)
	}
	if _, err := s.WhatsAppPartSent(t.Context(), db.WhatsAppPartSentParams{ChannelID: ch.ID, PartID: "run:7:0"}); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a text part 29 days old is still kept: %v", err)
	}
	age("31 days")
	if _, err := find("P1"); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a poll 31 days old is still kept: %v", err)
	}
}

func containsString(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}

const beforeWhatsAppAccounts = 20261115090000

func TestTheWhatsAppAccountsRollBack(t *testing.T) {
	s := migrationStore(t)
	if _, err := s.Migrate(t.Context()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	waChannel(t, s)
	if _, err := s.pool.Exec(t.Context(), `CREATE TABLE whatsmeow.whatsmeow_device (jid text)`); err != nil {
		t.Fatal(err)
	}

	downTo(t, s, beforeWhatsAppAccounts)
	for _, q := range []string{
		`SELECT count(*) FROM information_schema.tables WHERE table_name IN ('whatsapp_accounts', 'whatsapp_sent')`,
		`SELECT count(*) FROM information_schema.schemata WHERE schema_name = 'whatsmeow'`,
	} {
		if n := count(t, s, q); n != 0 {
			t.Errorf("rolled back, %q still finds %d", q, n)
		}
	}
	migrateAgain(t, s)
}

// Asking to pair works before any role has made the row, and each request
// is a new one: the number moves on and what the last one showed is gone.
func TestAskingToPairIsANewRequestEachTime(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	team := mustCreate(t, s, "wa-pair "+uuid.NewString()[:8])
	ch := mustCreateChannel(t, s, team.ID, "whatsapp", "number")
	qr, code, phone := "qr", "code", "919876543210"

	if err := s.RequestWhatsAppPairing(t.Context(), db.RequestWhatsAppPairingParams{ChannelID: ch.ID, Method: &qr}); err != nil {
		t.Fatalf("RequestWhatsAppPairing before any role: %v", err)
	}
	leased(t, s, "a", 60, ch.ID)
	shown := "2@old"
	if _, err := s.SetWhatsAppPairing(t.Context(), db.SetWhatsAppPairingParams{ChannelID: ch.ID, Holder: "a", Seq: 1, Qr: &shown}); err != nil {
		t.Fatal(err)
	}
	if err := s.RequestWhatsAppPairing(t.Context(), db.RequestWhatsAppPairingParams{ChannelID: ch.ID, Method: &code, Phone: &phone}); err != nil {
		t.Fatal(err)
	}

	r := leased(t, s, "a", 60, ch.ID)[ch.ID]
	if r.PairSeq != 2 || r.PairSeen != 1 || *r.PairMethod != "code" || *r.PairPhone != phone {
		t.Fatalf("account = %+v; want request 2, a code for the number, 1 taken", r)
	}
	acc, err := s.GetWhatsAppAccount(t.Context(), db.GetWhatsAppAccountParams{ChannelID: ch.ID, StaleSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	if acc.State != "pairing" || acc.PairQr != nil || !acc.Held {
		t.Errorf("account = %+v; want pairing, the old QR gone, held", acc)
	}
	if _, err := s.pool.Exec(t.Context(), `UPDATE whatsapp_accounts SET heartbeat_at = now() - interval '5 minutes' WHERE channel_id = $1`, ch.ID); err != nil {
		t.Fatal(err)
	}
	if acc, _ := s.GetWhatsAppAccount(t.Context(), db.GetWhatsAppAccountParams{ChannelID: ch.ID, StaleSeconds: 60}); acc.Held {
		t.Error("a holder silent five minutes still holds it")
	}
}

// onNumber links ch to phone as a device of its own, as a pairing does.
func onNumber(t *testing.T, s *Store, ch db.Channel, phone string, device int, word *string) {
	t.Helper()
	jid := phone + ":" + string(rune('0'+device)) + "@s.whatsapp.net"
	if _, err := s.pool.Exec(t.Context(),
		`UPDATE whatsapp_accounts SET state = 'connected', jid = $2, phone = $3 WHERE channel_id = $1`, ch.ID, jid, phone); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(t.Context(), `UPDATE bots SET trigger_word = $2 WHERE id = $1`, ch.ID, word); err != nil {
		t.Fatal(err)
	}
}

// Every channel on a number hears every message to it, so each learns the
// others' words, and none learns a word of a channel on another number.
func TestAChannelLearnsTheWordsOfTheOthersOnItsNumber(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	phone := "9190" + uuid.NewString()[:8]
	a, b, alone := waChannel(t, s), waChannel(t, s), waChannel(t, s)
	onNumber(t, s, a, phone, 1, new("@Dhars"))
	onNumber(t, s, b, phone, 2, nil)
	onNumber(t, s, alone, "9191"+uuid.NewString()[:8], 1, new("@Solo"))

	got := leased(t, s, "words/1", 60, a.ID, b.ID, alone.ID)
	if w := got[a.ID].SharedWords; len(w) != 1 || w[0] != "" {
		t.Errorf("a learned %q; want b's, which is none", w)
	}
	if w := got[b.ID].SharedWords; len(w) != 1 || w[0] != "@Dhars" {
		t.Errorf("b learned %q; want @Dhars", w)
	}
	if w := got[alone.ID].SharedWords; len(w) != 0 {
		t.Errorf("a channel alone on its number learned %q", w)
	}
	if w, err := s.WhatsAppSharedWords(t.Context(), b.ID); err != nil || len(w) != 1 || w[0] != "@Dhars" {
		t.Errorf("WhatsAppSharedWords = %q, %v", w, err)
	}
	sharers, err := s.ListWhatsAppSharers(t.Context(), a.ID)
	if err != nil || len(sharers) != 1 || sharers[0].ChannelID != b.ID || sharers[0].TeamID != b.TeamID {
		t.Errorf("ListWhatsAppSharers = %+v, %v; want b, with its team", sharers, err)
	}
}

// A word is changed with the number held: a refusal writes nothing, and two
// changes on one number take turns, so the second sees the first's word.
func TestAWordIsChangedWithItsNumberHeld(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	phone := "9192" + uuid.NewString()[:8]
	a, b := waChannel(t, s), waChannel(t, s)
	onNumber(t, s, a, phone, 1, nil)
	onNumber(t, s, b, phone, 2, nil)

	refused := errors.New("refused")
	_, _, err := s.UpdateChannelOnItsNumber(t.Context(), db.UpdateChannelParams{ID: a.ID, TeamID: a.TeamID}, db.UpdateBotParams{TriggerWord: new("@Dhars")},
		func([]db.Bot, []db.ListWhatsAppSharersRow) error { return refused })
	if !errors.Is(err, refused) {
		t.Fatalf("err = %v", err)
	}
	if n := count(t, s, `SELECT count(*) FROM bots WHERE id = '`+a.ID.String()+`' AND trigger_word IS NOT NULL`); n != 0 {
		t.Error("a refused change was written")
	}

	// a's change holds the number until b's starts; b's check then sees a's
	// word, committed, rather than the none it would have seen beside it.
	inside, release := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		_, _, _ = s.UpdateChannelOnItsNumber(t.Context(), db.UpdateChannelParams{ID: a.ID, TeamID: a.TeamID}, db.UpdateBotParams{TriggerWord: new("@Dhars")},
			func([]db.Bot, []db.ListWhatsAppSharersRow) error { close(inside); <-release; return nil })
	})
	<-inside
	seen := make(chan []db.ListWhatsAppSharersRow, 1)
	wg.Go(func() {
		_, _, _ = s.UpdateChannelOnItsNumber(t.Context(), db.UpdateChannelParams{ID: b.ID, TeamID: b.TeamID}, db.UpdateBotParams{TriggerWord: new("@Fduv")},
			func(_ []db.Bot, others []db.ListWhatsAppSharersRow) error { seen <- others; return nil })
	})
	// b must wait while a holds the number: a check that runs now reads the
	// words as they were before a's change.
	select {
	case got := <-seen:
		close(release)
		wg.Wait()
		t.Fatalf("b's check ran while a held the number, and saw %+v", got)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	wg.Wait()
	others := <-seen
	if len(others) != 1 || others[0].TriggerWord == nil || *others[0].TriggerWord != "@Dhars" {
		t.Errorf("b's check saw %+v; want a's word, committed before it ran", others)
	}
}

// A number whose channel has lost its bot is passed over by the lease and
// listed for the role to report; one with its bot is leased and not listed.
func TestANumberWithoutABotIsListedNotLeased(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	whole, broken := waChannel(t, s), waChannel(t, s)
	exec(t, s, `DELETE FROM bots WHERE id = $1`, broken.ID)

	got := leased(t, s, "test/botless", 60, whole.ID, broken.ID)
	if _, ok := got[whole.ID]; !ok {
		t.Error("the number with its bot was not leased")
	}
	if _, ok := got[broken.ID]; ok {
		t.Error("the number without a bot was leased")
	}
	ids, err := s.WhatsAppAccountsWithoutBot(t.Context())
	if err != nil {
		t.Fatalf("WhatsAppAccountsWithoutBot: %v", err)
	}
	listed := map[uuid.UUID]bool{}
	for _, id := range ids {
		listed[id] = true
	}
	if !listed[broken.ID] || listed[whole.ID] {
		t.Errorf("listed %v; want the number without a bot, not the other", ids)
	}
}

// The lease carries the channel's other bots, oldest first, without its
// first.
func TestTheLeaseCarriesTheOtherBots(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	ch := waChannel(t, s)
	agents := []uuid.UUID{insertAgent(t, s, ch.TeamID, "a1"), insertAgent(t, s, ch.TeamID, "a2")}
	for i, a := range agents {
		exec(t, s, `INSERT INTO bots (team_id, channel_id, agent_id, name, trigger_word, created_at)
			VALUES ($1, $2, $3, $4, $5, now() + make_interval(secs => $6))`,
			ch.TeamID, ch.ID, a, "bot"+string(rune('0'+i)), "@w"+string(rune('0'+i)), i)
	}
	row := leased(t, s, "role-other-bots", 60, ch.ID)[ch.ID]
	var others []struct {
		AgentID     uuid.UUID `json:"agent_id"`
		TriggerWord string    `json:"trigger_word"`
	}
	if err := json.Unmarshal(row.OtherBots, &others); err != nil {
		t.Fatal(err)
	}
	if len(others) != 2 || others[0].AgentID != agents[0] || others[1].TriggerWord != "@w1" {
		t.Errorf("other bots = %+v, want the two, oldest first", others)
	}
}

// A message any channel on a number sent is found by the number, whatever
// device suffix its account's jid carries; another number's is not.
func TestASentMessageIsFoundByItsNumber(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	ch := waChannel(t, s)
	exec(t, s, `UPDATE whatsapp_accounts SET jid = '919000000001:12@s.whatsapp.net' WHERE channel_id = $1`, ch.ID)
	if err := s.RecordWhatsAppPart(t.Context(), db.RecordWhatsAppPartParams{ChannelID: ch.ID, PartID: "p-1", MessageID: "MSG-1"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		number, id string
		want       bool
	}{
		{"919000000001", "MSG-1", true},
		{"919000000002", "MSG-1", false},
		{"919000000001", "MSG-2", false},
	} {
		got, err := s.WhatsAppSentOnNumber(t.Context(), db.WhatsAppSentOnNumberParams{MessageID: c.id, Number: c.number})
		if err != nil || got != c.want {
			t.Errorf("sent %s on %s = %v, %v; want %v", c.id, c.number, got, err, c.want)
		}
	}
	if !scalar[bool](t, s, `SELECT i.indisvalid FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid WHERE c.relname = 'whatsapp_sent_message_idx'`) {
		t.Error("whatsapp_sent_message_idx is not valid")
	}
}

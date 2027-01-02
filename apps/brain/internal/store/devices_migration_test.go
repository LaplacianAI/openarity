package store

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

// 20261231095000_devices.sql, 20261231095100_messages_device_key.sql after
// it, and the version before.
const (
	devicesTable       = 20261231095000
	messagesDeviceKey  = 20261231095100
	beforeDevicesTable = 20261231094800
)

// columnsOfToday lends a database from before them what the brain of today reads
// of a channel and of a member, writes of a message, and calls as it starts a
// run, for as long as a test
// makes some. What it returns takes that back.
func columnsOfToday(t *testing.T, s *Store) (later func()) {
	t.Helper()
	exec(t, s, `ALTER TABLE channels ADD COLUMN fast_model text`)
	exec(t, s, `ALTER TABLE messages ADD COLUMN unasked boolean NOT NULL DEFAULT false, ADD COLUMN notice boolean NOT NULL DEFAULT false`)
	exec(t, s, `ALTER TABLE team_members ADD COLUMN memory_learn boolean NOT NULL DEFAULT true, ADD COLUMN memory_learn_since timestamptz NOT NULL DEFAULT now()`)
	exec(t, s, `CREATE FUNCTION agent_transcript(c uuid, a uuid, h boolean, b boolean, person uuid) RETURNS text
		LANGUAGE sql STABLE AS 'SELECT agent_transcript(c, a, h, b)'`)
	return func() {
		t.Helper()
		exec(t, s, `DROP FUNCTION agent_transcript(uuid, uuid, boolean, boolean, uuid)`)
		exec(t, s, `ALTER TABLE channels DROP COLUMN fast_model`)
		exec(t, s, `ALTER TABLE messages DROP COLUMN notice, DROP COLUMN unasked`)
		exec(t, s, `ALTER TABLE team_members DROP COLUMN memory_learn_since, DROP COLUMN memory_learn`)
	}
}

// Going back leaves a database the brain before it can run on: no channel of
// a kind it does not know, whatever was said there, and everything else as
// it was. Coming forward again works on what is left.
func TestTheDevicesMigrationGoesBackWithTheAppInUse(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), messagesDeviceKey); err != nil {
		t.Fatalf("UpTo(%d): %v", messagesDeviceKey, err)
	}
	later := columnsOfToday(t, s)
	a := newApp(t, s, "in-use")
	id, _ := a.link(t, a.person, "Mac")
	a.says(t, a.person, &id, "hello")
	rawRun(t, s, runFixture{a.team, a.chat(t, a.person).ID, insertAgent(t, s, a.team, "triage")}, "session:x")
	c := newBotConversation(t, s, "stays", nil, a.team)
	kept := c.says(t, s, "s-1", "on Slack")
	later()

	if _, err := p.DownTo(t.Context(), beforeDevicesTable); err != nil {
		t.Fatalf("DownTo(%d): %v", beforeDevicesTable, err)
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM channels WHERE provider = 'device'`); n != 0 {
		t.Errorf("%d app channels left for a brain that knows none", n)
	}
	for _, gone := range []string{`to_regclass('devices')`, `to_regclass('messages_device_idx')`, `to_regclass('channels_team_device_key')`} {
		if scalar[bool](t, s, `SELECT `+gone+` IS NOT NULL`) {
			t.Errorf("%s is still there", gone)
		}
	}
	if scalar[bool](t, s, `SELECT EXISTS (SELECT 1 FROM pg_proc WHERE proname = 'read_live')`) {
		t.Error("read_live is still there")
	}
	if got := scalar[uuid.UUID](t, s, `SELECT id FROM messages`); got != kept {
		t.Errorf("the message left is %s, want the one on Slack, %s", got, kept)
	}

	if _, err := p.UpTo(t.Context(), messagesDeviceKey); err != nil {
		t.Fatalf("UpTo(%d) again: %v", messagesDeviceKey, err)
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM pg_constraint WHERE conname = 'messages_device_fkey' AND convalidated`); n != 1 {
		t.Error("messages.device_id has no key that is known to hold")
	}
}

// The index is built beside the writers, so what a device's row going looks
// up is found by it and never by reading every message.
func TestMessagesOfADeviceAreFoundByTheirIndex(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	if !scalar[bool](t, s, `SELECT indisvalid FROM pg_index WHERE indexrelid = 'messages_device_idx'::regclass`) {
		t.Fatal("messages_device_idx is not valid")
	}
	a := newApp(t, s, "indexed")
	id, _ := a.link(t, a.person, "Mac")
	conn, err := s.pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	// A small table is read whole whatever its indexes: only whether this one
	// can serve is asked.
	if _, err := conn.Exec(t.Context(), `SET enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	rows, err := conn.Query(t.Context(), `EXPLAIN UPDATE messages SET device_id = NULL WHERE device_id = '`+id.String()+`'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	plan := ""
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan += line + "\n"
	}
	if !strings.Contains(plan, "messages_device_idx") {
		t.Errorf("the lookup does not use the index:\n%s", plan)
	}
}

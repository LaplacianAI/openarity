package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// Open keeps a script's first start; Begin writes over a call that asked to
// wait and never over one that ended; End writes over its Begin or alone;
// the record goes with its run.
func TestTheJournalKeepsAScriptsCalls(t *testing.T) {
	f := newExecFixture(t, newScripted())
	j := journal{store: f.store, run: f.run}
	ctx := t.Context()
	first := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

	if got, err := j.Open(ctx, "c1@ab", first); err != nil || !got.Equal(first) {
		t.Fatalf("Open = %v, %v; want %v", got, err, first)
	}
	if got, err := j.Open(ctx, "c1@ab", first.Add(time.Hour)); err != nil || !got.Equal(first) {
		t.Errorf("Open again = %v, %v; want the first start kept", got, err)
	}

	if _, found, err := j.Lookup(ctx, "c1@ab", 1); err != nil || found {
		t.Fatalf("Lookup before a call = %v, %v", found, err)
	}
	args := json.RawMessage(`{"q": "acme"}`)
	if err := j.Begin(ctx, "c1@ab", 1, "crm__search", args); err != nil {
		t.Fatal(err)
	}
	if e, found, err := j.Lookup(ctx, "c1@ab", 1); err != nil || !found || e.Done || e.Suspended || e.Name != "crm__search" {
		t.Errorf("a begun call reads %+v, %v, %v; want neither done nor suspended", e, found, err)
	}
	done := agent.JournalEntry{Name: "crm__search", Args: args, Done: true, Output: "3 rows", Failure: "", Files: 2}
	if err := j.End(ctx, "c1@ab", 1, done); err != nil {
		t.Fatal(err)
	}
	if err := j.Begin(ctx, "c1@ab", 1, "crm__search", args); err != nil {
		t.Fatal(err)
	}
	e, _, err := j.Lookup(ctx, "c1@ab", 1)
	if err != nil || !e.Done || e.Output != "3 rows" || e.Files != 2 || !sameArgs(e.Args, args) {
		t.Errorf("an ended call begun again reads %+v, %v; want it kept as it ended", e, err)
	}

	if err := j.End(ctx, "c1@ab", 2, agent.JournalEntry{Name: "mail__send", Args: args, Suspended: true}); err != nil {
		t.Fatal(err)
	}
	if e, _, _ := j.Lookup(ctx, "c1@ab", 2); !e.Suspended || e.Done {
		t.Errorf("a call that asked to wait reads %+v", e)
	}
	if err := j.Begin(ctx, "c1@ab", 2, "mail__send", args); err != nil {
		t.Fatal(err)
	}
	if e, _, _ := j.Lookup(ctx, "c1@ab", 2); e.Suspended || e.Done {
		t.Errorf("a waiting call begun reads %+v; want begun", e)
	}

	f.mustExec(t, `DELETE FROM runs WHERE id = $1`, f.run)
	var left int
	f.mustScan(t, `SELECT (SELECT count(*) FROM code_cells) + (SELECT count(*) FROM code_calls)`, nil, &left)
	if left != 0 {
		t.Errorf("%d rows of the record outlived the run", left)
	}
}

func sameArgs(a, b json.RawMessage) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && jsonEqual(x, y)
}

func jsonEqual(x, y any) bool {
	a, _ := json.Marshal(x)
	b, _ := json.Marshal(y)
	return string(a) == string(b)
}

const stoppedSource = `const c = await tools.crm__search({q: "acme"}); await tools.mail__send({to: c}); return await tools.mail__send({to: "again"})`

// codeCall is the run_code call of stoppedSource.
func codeCall(id string) agent.Message {
	args, _ := json.Marshal(map[string]string{"source": stoppedSource})
	return agent.Message{Role: agent.RoleAssistant, ToolCalls: []agent.ToolCall{{ID: id, Name: agent.RunCodeToolName, Arguments: args}}}
}

// recordStopped is the record a worker leaves when it stops during
// stoppedSource's third call: one finished, one failed, one begun.
func (f *execFixture) recordStopped(t *testing.T, run any, id string) {
	t.Helper()
	key := agent.CellKey(id, stoppedSource)
	f.mustExec(t, `INSERT INTO code_cells (run_id, cell_key, started_at) VALUES ($1, $2, now())`, run, key)
	f.mustExec(t, `INSERT INTO code_calls (run_id, cell_key, seq, tool, args, state, output, failure) VALUES
		($1, $2, 1, 'crm__search', '{}', 'done', 'billing@acme.example', ''),
		($1, $2, 2, 'mail__send', '{}', 'done', '', 'the address
		bounced'),
		($1, $2, 3, 'mail__send', '{}', 'started', '', '')`, run, key)
}

const stoppedAccount = "The worker stopped during this script. These calls finished:\n" +
	"  1 crm__search ok\n" +
	"  2 mail__send failed: the address bounced\n" +
	"These may or may not have happened: 3 mail__send\n" +
	"Decide what is left; nothing was made again."

// A run resumed after its worker stopped during a script is told what the
// script's calls did, and makes none of them again.
func TestAResumedRunIsToldWhatItsStoppedScriptDid(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("one send failed; I will not send again", 1, 1)))
	f.resumes(t, []agent.Message{userSaid(runInput), codeCall("c1")})
	f.recordStopped(t, f.run, "c1")

	f.mustExecute(t)

	if said := resultOf(f.model.requests()[0].Messages, "c1"); said != stoppedAccount {
		t.Errorf("run_code reads %q, want\n%s", said, stoppedAccount)
	}
	wantStatus(t, f.row(t), "succeeded", "")
}

// A new run in the conversation closes the script an earlier run's worker
// stopped during with that run's record.
func TestANewRunIsToldWhatAnEarlierRunsStoppedScriptDid(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("noted", 1, 1)))
	earlier := f.run
	if err := f.sessions.Save(t.Context(), transcriptOf(f.row(t)), []agent.Message{userSaid("send it"), codeCall("c1")}); err != nil {
		t.Fatal(err)
	}
	f.recordStopped(t, earlier, "c1")
	f.mustExec(t, `UPDATE runs SET status = 'failed', error = 'the worker stopped', finished_at = now() WHERE id = $1`, earlier)
	// An older run of the transcript whose call had the same id and script:
	// the latest run's record is the one read.
	older, err := f.store.CreateRun(t.Context(), db.CreateRunParams{
		ID: uuid.New(), TeamID: f.team, SessionID: f.row(t).SessionID, AgentID: f.agent, Input: runInput,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.mustExec(t, `INSERT INTO code_cells (run_id, cell_key, started_at) VALUES ($1, $2, now() - interval '1 day')`,
		older.ID, agent.CellKey("c1", stoppedSource))
	f.mustExec(t, `INSERT INTO code_calls (run_id, cell_key, seq, tool, args, state) VALUES ($1, $2, 1, 'old__tool', '{}', 'started')`,
		older.ID, agent.CellKey("c1", stoppedSource))
	f.mustExec(t, `UPDATE runs SET status = 'failed', error = 'the worker stopped', finished_at = now() WHERE id = $1`, older.ID)
	next, err := f.store.CreateRun(t.Context(), db.CreateRunParams{
		ID: uuid.New(), TeamID: f.team, SessionID: f.row(t).SessionID, AgentID: f.agent, Input: runInput,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.run = next.ID

	f.mustExecute(t)

	if said := resultOf(f.model.requests()[0].Messages, "c1"); said != stoppedAccount {
		t.Errorf("run_code reads %q, want the earlier run's record", said)
	}
}

// codeCalls is a CodeStore that holds one script's calls.
type codeCalls struct {
	CodeStore
	key  string
	rows []db.ListCodeCellCallsRow
	err  error
}

func (s codeCalls) ListCodeCellCalls(_ context.Context, arg db.ListCodeCellCallsParams) ([]db.ListCodeCellCallsRow, error) {
	if arg.CellKey != s.key {
		return nil, s.err
	}
	return s.rows, s.err
}

func TestAScriptsAccount(t *testing.T) {
	t.Parallel()
	call := codeCall("c1").ToolCalls[0]
	key := agent.CellKey("c1", stoppedSource)
	row := func(seq int64, tool, state, failure string) db.ListCodeCellCallsRow {
		return db.ListCodeCellCallsRow{Seq: seq, Tool: tool, Args: []byte(`{}`), State: state, Failure: failure}
	}

	for name, tc := range map[string]struct {
		call agent.ToolCall
		rows []db.ListCodeCellCallsRow
		want string
	}{
		"not a script":     {call: agent.ToolCall{ID: "c1", Name: GraphToolName, Arguments: call.Arguments}, rows: []db.ListCodeCellCallsRow{row(1, "a", "done", "")}},
		"no source":        {call: agent.ToolCall{ID: "c1", Name: agent.RunCodeToolName, Arguments: []byte(`{`)}, rows: []db.ListCodeCellCallsRow{row(1, "a", "done", "")}},
		"no calls":         {call: call},
		"only finished":    {call: call, rows: []db.ListCodeCellCallsRow{row(1, "a", "done", "")}, want: "The worker stopped during this script. These calls finished:\n  1 a ok\nDecide what is left; nothing was made again."},
		"only unknown":     {call: call, rows: []db.ListCodeCellCallsRow{row(1, "a", "started", "")}, want: "The worker stopped during this script.\nThese may or may not have happened: 1 a\nDecide what is left; nothing was made again."},
		"asked to wait":    {call: call, rows: []db.ListCodeCellCallsRow{row(1, "a", "suspended", "")}, want: "The worker stopped during this script. These calls finished:\n  1 a asked to wait, and was not made\nDecide what is left; nothing was made again."},
		"through the call": {call: call, rows: []db.ListCodeCellCallsRow{{Seq: 1, Tool: agent.CallToolName, Args: []byte(`{"name":"crm__search","arguments":{}}`), State: "done"}}, want: "The worker stopped during this script. These calls finished:\n  1 crm__search ok\nDecide what is left; nothing was made again."},
	} {
		got, err := scriptAccount(t.Context(), codeCalls{key: key, rows: tc.rows}, "t", tc.call)
		if err != nil || got != tc.want {
			t.Errorf("%s: account = %q, %v; want %q", name, got, err, tc.want)
		}
	}

	long := strings.Repeat("é", 300)
	var many []db.ListCodeCellCallsRow
	for i := range int64(200) {
		many = append(many, row(i+1, "mail__send", "done", long))
	}
	got, err := scriptAccount(t.Context(), codeCalls{key: key, rows: many}, "t", call)
	if err != nil || len(got) > accountMax || !strings.HasPrefix(got, "The worker stopped") {
		t.Errorf("a long account is %d bytes, %v; want at most %d", len(got), err, accountMax)
	}
	if line := strings.Split(got, "\n")[1]; len(line) > accountFailureMax+len("  1 mail__send failed: ") {
		t.Errorf("one failure reads %d bytes", len(line))
	}

	broken := errors.New("the database is down")
	if _, err := scriptAccount(t.Context(), codeCalls{key: key, err: broken}, "t", call); !errors.Is(err, broken) {
		t.Errorf("a failed read = %v, want it returned", err)
	}
}

// A call whose account cannot be read leaves the transcript as it was.
func TestAnAccountThatCannotBeReadFailsTheClose(t *testing.T) {
	t.Parallel()
	broken := errors.New("the database is down")
	got, err := closeCallsWith([]agent.Message{userSaid("go"), codeCall("c1")}, func(agent.ToolCall) (string, error) { return "", broken })
	if !errors.Is(err, broken) || got != nil {
		t.Errorf("closeCallsWith = %v, %v; want the error", got, err)
	}
	got, err = closeCallsWith([]agent.Message{userSaid("go"), codeCall("c1")}, func(agent.ToolCall) (string, error) { return "it ran", nil })
	if err != nil || len(got) != 3 || got[2].Text() != "it ran" {
		t.Errorf("closeCallsWith = %+v, %v; want the account as c1's result", got, err)
	}
}

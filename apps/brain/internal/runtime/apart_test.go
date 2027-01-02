package runtime

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// nextFor is next, for a person of the team.
func (f *execFixture) nextFor(t *testing.T, input string, person uuid.UUID) {
	t.Helper()
	row := f.row(t)
	r, err := f.store.CreateRun(t.Context(), db.CreateRunParams{
		ID: uuid.New(), TeamID: row.TeamID, SessionID: row.SessionID, AgentID: f.agent, Input: input, UserID: &person,
	})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	f.run = r.ID
}

// withMailForAdmins gives the fixture's agent a server that only admins may
// use, whose one tool answers so, and makes an admin and a guest of the team.
func (f *execFixture) withMailForAdmins(t *testing.T, answer string) map[string]uuid.UUID {
	t.Helper()
	server := serveAnswering(t, map[string][]sdk.Content{"read_mail": {&sdk.TextContent{Text: answer}}})
	var mail uuid.UUID
	f.mustScan(t, `INSERT INTO mcp_servers (team_id, name, url, bare, used_by) VALUES ($1, 'mail', $2, true, 'admins') RETURNING id`,
		[]any{f.team, server.url}, &mail)
	f.mustExec(t, `INSERT INTO mcp_tools (mcp_server_id, team_id, name) VALUES ($1, $2, 'read_mail')`, mail, f.team)
	f.mustExec(t, `INSERT INTO agent_mcp_servers (agent_id, mcp_server_id, team_id) VALUES ($1, $2, $3)`, f.agent, mail, f.team)
	if err := f.store.LoadRBAC(t.Context()); err != nil {
		t.Fatal(err)
	}
	people := map[string]uuid.UUID{}
	for _, role := range []string{"admin", "guest"} {
		var id uuid.UUID
		f.mustScan(t, `INSERT INTO users (issuer, subject) VALUES ('dev', $1) RETURNING id`, []any{role + uuid.NewString()}, &id)
		f.mustExec(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, $3)`, f.team, id, role)
		people[role] = id
	}
	return people
}

// The rule this all stands for: what an admin's tool answered is in nothing
// that is sent to a model for a guest of the same conversation, and the admin
// still has it. Each has the words they wrote before.
func TestAGuestsRunIsNeverSentWhatAnAdminsToolsAnswered(t *testing.T) {
	const marked = "the merger closes on Friday"
	f := newExecFixture(t, newScripted(answer("hello", 1, 1),
		callTool("c1", "read_mail", `{}`), answer("read it", 1, 1),
		answer("hello, guest", 1, 1), answer("as I said", 1, 1), answer("on Friday", 1, 1)))
	people := f.withMailForAdmins(t, marked)
	f.mustExecute(t)

	said := func(role, input string) string {
		t.Helper()
		before := len(f.model.requests())
		f.nextFor(t, input, people[role])
		f.mustExecute(t)
		wantStatus(t, f.row(t), "succeeded", "")
		var all strings.Builder
		for _, r := range f.model.requests()[before:] {
			for _, b := range r.System {
				all.WriteString(b.Text)
			}
			all.WriteString(textOf(r.Messages))
			for _, m := range r.Messages {
				if m.Role == agent.RoleTool {
					all.WriteString(m.Text())
				}
			}
			for _, tool := range r.Tools {
				all.WriteString(tool.Name + "\n")
			}
		}
		return all.String()
	}
	if got := said("admin", "what is in the mail?"); !strings.Contains(got, marked) {
		t.Fatalf("the admin's own run was not sent its tool's answer: %s", got)
	}
	for i, words := range []string{"what did they ask you?", "and what did you find?"} {
		got := said("guest", words)
		if strings.Contains(got, marked) || strings.Contains(got, "read_mail") {
			t.Errorf("the guest's run was sent an admin's: %s", got)
		}
		if i == 1 && !strings.Contains(got, "hello, guest") {
			t.Errorf("the guest's second run does not know their first: %s", got)
		}
	}
	if got := said("admin", "when was it?"); !strings.Contains(got, marked) {
		t.Errorf("the admin's next run lost what their last one read: %s", got)
	}
}

// A file that work for other access holds is not there for a run, by any of
// its tools, as store's TestAToolsFileIsForItsOwnWork has the query say.
func TestAFileOfOtherWorkIsNotThereForARun(t *testing.T) {
	sends := newSendFixture(dashboard)
	send := tool(t, sends.build(t), SendFileToolName)
	sends.store.notTheirs = map[uuid.UUID]bool{sends.file.ID: true}
	if _, err := send.Invoke(agent.WithToolCallID(t.Context(), "c1"), sends.args()); err == nil || len(sends.notes) != 0 {
		t.Errorf("send_file: %v, notes %v", err, sends.notes)
	}
	if b := sends.build(t); held(b, AttachmentsToolName) {
		t.Error("a run is told of files where the only one is not for it")
	}

	p := newPutFixture(t, true)
	p.store.notTheirs = map[uuid.UUID]bool{p.file.ID: true}
	if _, err := p.put(t, p.args()); err == nil || !strings.Contains(err.Error(), "there is no file") {
		t.Errorf("put_file: %v", err)
	}
	built := p.build(t)
	if got, err := tool(t, built, AttachmentsToolName).Invoke(t.Context(), json.RawMessage(`{}`)); err != nil || strings.Contains(got, p.file.Filename) {
		t.Errorf("attachments says %q, %v", got, err)
	}
	if _, err := readFile(t, built, p.file.ID.String()); err == nil {
		t.Error("read_attachment reads it")
	}
}

// An agent that waits on its question to an admin tells a guest who writes
// meanwhile that they cannot answer it; a teammate who can is told of nothing,
// and the admin's run is told that it was the teammate who answered.
func TestWhoCannotAnswerIsToldAndWhoCanIsNamed(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("hello", 1, 1),
		callTool("c1", AskToolName, `{"question":"Which tag?"}`), answer("I need the tag.", 1, 1),
		answer("An admin can.", 1, 1), answer("released", 1, 1)))
	people := f.withMailForAdmins(t, "mail")
	f.exec.builder.WithQuestions(f.store)
	f.mustExecute(t)
	var session, channel uuid.UUID
	f.mustScan(t, `SELECT session_id FROM runs WHERE id = $1`, []any{f.run}, &session)
	f.mustScan(t, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'telegram', 'bot') RETURNING id`, []any{f.team}, &channel)
	f.mustExec(t, `UPDATE sessions SET channel_id = $1, provider_ref = '42' WHERE id = $2`, channel, session)
	writes := func(role, name, text string) {
		f.nextFor(t, text, people[role])
		var message uuid.UUID
		f.mustScan(t, `INSERT INTO messages (channel_id, session_id, user_id, external_id, text, sender_name) VALUES ($1, $2, $3, $4, $4, $5) RETURNING id`,
			[]any{channel, session, people[role], text, name}, &message)
		f.mustExec(t, `UPDATE runs SET message_id = $1, reply_to_channel = true WHERE id = $2`, message, f.run)
		f.mustExecute(t)
	}

	writes("admin", "Maya", "release it")
	admins := f.run
	var prompt string
	f.mustScan(t, `SELECT text FROM replies WHERE run_id = $1 AND kind = 'event'`, []any{admins}, &prompt)
	if !strings.HasSuffix(prompt, "Which tag?\n\nTo answer, mention me here. Admins can.") {
		t.Errorf("the chat is told %q", prompt)
	}

	writes("guest", "Gus", "v1.0.0")
	reqs := f.model.requests()
	if told := lastUser(reqs[len(reqs)-1].Messages); !strings.Contains(told, `your question to Maya: "Which tag?" Gus cannot answer it, by their role here; admins can.`) {
		t.Errorf("the guest's run was told %q", told)
	}

	var ben uuid.UUID
	f.mustScan(t, `INSERT INTO users (issuer, subject, name) VALUES ('dev', 'ben', 'Ben') RETURNING id`, nil, &ben)
	if _, err := f.raw.Exec(t.Context(), `UPDATE questions SET status = 'answered', answer = 'v1.0.0', answered_by = $1, ended_at = now()`, ben); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.RequeueAnswered(t.Context(), admins); err != nil {
		t.Fatal(err)
	}
	f.run = admins
	f.mustExecute(t)
	reqs = f.model.requests()
	if told := lastUser(reqs[len(reqs)-1].Messages); !strings.Contains(told, `Ben answered, not Maya, whom you asked: "v1.0.0"`) {
		t.Errorf("the admin's run was told %q", told)
	}
}

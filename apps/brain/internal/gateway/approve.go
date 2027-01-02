package gateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/approval"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// Approvals is what answering a request from the chat needs: the requests
// waiting in a conversation, its answer and event, and the brain's notice
// about it.
type Approvals interface {
	ListPendingApprovalsBySession(ctx context.Context, sessionID uuid.UUID) ([]db.Approval, error)
	GetApproval(ctx context.Context, arg db.GetApprovalParams) (db.Approval, error)
	GetOwnApprovalByCode(ctx context.Context, arg db.GetOwnApprovalByCodeParams) (db.Approval, error)
	GetApprovalPrompt(ctx context.Context, arg db.GetApprovalPromptParams) (db.GetApprovalPromptRow, error)
	ListApprovalsByIDs(ctx context.Context, arg db.ListApprovalsByIDsParams) ([]db.Approval, error)
	DecideApproval(ctx context.Context, arg db.DecideApprovalParams) (db.Approval, error)
	InsertNotice(ctx context.Context, arg db.InsertNoticeParams) (int64, error)
}

// PollOptions is the options of the poll a platform with neither buttons
// nor a keyboard asks with, approve first. A vote comes back as the hash of
// the option, so the code in each is what names the request.
func PollOptions(code string) []string {
	return []string{"Approve " + code, "Decline " + code}
}

// readsAsApproval is whether a poll option is one PollOptions draws, for a
// code as one is drawn: a vote matched by hash alone would be taken for an
// answer to the request with that code. It asks PollOptions itself, so it
// holds whatever words an approval's poll uses. "Approve all" is not one.
func readsAsApproval(option string) bool {
	i := strings.LastIndexByte(option, ' ')
	if i < 0 {
		return false
	}
	code := option[i+1:]
	return approval.IsCode(code) && slices.Contains(PollOptions(code), option)
}

// typed reads a typed answer: the whole message, once the channel's word and
// any mention are taken out, is yes, no, y or n, and at most a code. Anything
// else, a "yes 7K2F" inside a sentence too, is not an answer.
func typed(text, trigger string) (Decision, string, bool) {
	d, code, ok := yesOrNo(text, trigger)
	if code = strings.ToUpper(code); !ok || code != "" && !approval.IsCode(code) {
		return "", "", false
	}
	return d, code, true
}

// YesCode is the code of a message that is a yes to what an agent proposed on a
// schedule or a watcher, and nothing else: "yes 4821", with the channel's word and
// any mention taken out. Who says it aloud may be heard in words: "yes, four eight two
// one". A request's code may be four digits as well, and is looked for first.
func YesCode(text, trigger string) (string, bool) {
	d, code, ok := yesOrNo(InDigits(text), trigger)
	if !ok || d != Approve || len(code) != YesCodeDigits || strings.Trim(code, "0123456789") != "" {
		return "", false
	}
	return code, true
}

// spokenDigits are the digits as they are said.
var spokenDigits = map[string]string{
	"zero": "0", "oh": "0", "one": "1", "two": "2", "three": "3", "four": "4",
	"five": "5", "six": "6", "seven": "7", "eight": "8", "nine": "9",
}

// InDigits is text with a code that ends it and was said aloud, digit by digit, as one
// word. Any other text stays as it is: fewer digits, or words after them, are no code.
func InDigits(text string) string {
	words := strings.Fields(text)
	if len(words) < YesCodeDigits {
		return text
	}
	from, code := len(words)-YesCodeDigits, ""
	for _, w := range words[from:] {
		bare := strings.ToLower(strings.Trim(w, ".,!?:;"))
		digit, ok := spokenDigits[bare]
		if !ok && len(bare) == 1 && bare[0] >= '0' && bare[0] <= '9' {
			digit, ok = bare, true
		}
		if !ok {
			return text
		}
		code += digit
	}
	return strings.Join(append(words[:from:from], code), " ")
}

// YesCodeDigits is how long such a code is: short to type, and unlikely to be in a
// message by chance.
const YesCodeDigits = 4

// yesOrNo is a message that is yes, no, y or n, and at most one word after it.
func yesOrNo(text, trigger string) (d Decision, after string, ok bool) {
	var words []string
	for _, w := range strings.Fields(text) {
		bare := strings.Trim(w, ".,!?:;")
		switch {
		case trigger != "" && strings.EqualFold(bare, trigger):
		case strings.HasPrefix(w, "@"), strings.HasPrefix(w, "<@"):
		case bare != "":
			words = append(words, bare)
		}
	}
	if len(words) == 0 || len(words) > 2 {
		return "", "", false
	}
	switch strings.ToLower(words[0]) {
	case "yes", "y":
		d = Approve
	case "no", "n":
		d = Decline
	default:
		return "", "", false
	}
	if len(words) == 2 {
		after = words[1]
	}
	return d, after, true
}

// chat is one answer given in a conversation, as it is being decided.
type chat struct {
	q       Queries
	ch      Channel
	s       db.Session
	m       Delivery
	message uuid.UUID
}

// answerTyped decides a typed answer, or says it is not one (handled false):
// the message is then an ordinary one. A code names one of the sender's own
// requests in the conversation, and a word that names none of them ("yes
// sure") is what they wrote. Only a code decides. A bare yes or no, while
// the sender has a request waiting and the message asks the bot, decides
// nothing and is told the code to reply with: a yes names no request, and read
// as an ordinary message it would give up the very request it meant to
// approve. In a group, a "yes" to nobody
// in particular is not one, while "yes 7K2F" is, as the footer asks for it,
// mention or not.
func answerTyped(ctx context.Context, c chat, addressed bool) (outcome, bool, error) {
	d, code, ok := typed(c.m.Text, c.ch.answering().Trigger)
	switch {
	case !ok:
		return outcome{}, false, nil
	case code != "":
		return c.answerCode(ctx, d, code)
	case !addressed:
		return outcome{}, false, nil
	}
	pending, err := c.q.ListPendingApprovalsBySession(ctx, c.s.ID)
	if err != nil {
		return outcome{}, false, fmt.Errorf("requests waiting in session %s: %w", c.s.ID, err)
	}
	var mine []db.Approval
	for _, a := range pending {
		if a.RequestedFor != nil && *a.RequestedFor == c.m.UserID {
			mine = append(mine, a)
		}
	}
	if len(mine) == 0 {
		return outcome{}, false, nil
	}

	maySelf, err := c.maySelf(ctx)
	if err != nil {
		return outcome{}, true, err
	}
	var askable []db.Approval
	for _, a := range mine {
		if approval.AsksInChat(a.RequireOther, maySelf) {
			askable = append(askable, a)
		}
	}
	if len(askable) == 0 {
		out, err := c.tell(ctx, mine[0].RootRunID, waitsForApprover, ReplyNotice{})
		return out, true, err
	}
	codes := make([]string, len(askable))
	for i, a := range askable {
		codes[i] = fmt.Sprintf("%s %s (%s)", d.word(), a.Code, approval.ToolName(a.Tool))
	}
	waiting := "A request is waiting."
	if len(askable) > 1 {
		waiting = fmt.Sprintf("%d requests are waiting.", len(askable))
	}
	out, err := c.tell(ctx, askable[0].RootRunID,
		waiting+" Reply with the code: "+strings.Join(codes, ", ")+".", ReplyNotice{})
	return out, true, err
}

// answerCode decides the sender's own request a typed code names. One
// answered already is said to be over, so a late or repeated yes is told
// where it stands rather than read as writing again.
func (c chat) answerCode(ctx context.Context, d Decision, code string) (outcome, bool, error) {
	a, err := c.q.GetOwnApprovalByCode(ctx, db.GetOwnApprovalByCodeParams{
		SessionID: c.s.ID, Code: code, RequestedFor: c.m.UserID,
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return outcome{}, false, nil
	case err != nil:
		return outcome{}, false, fmt.Errorf("request %s in session %s: %w", code, c.s.ID, err)
	case a.Status != "pending":
		out, err := c.tell(ctx, a.RootRunID, code+" is no longer waiting. "+over(a), ReplyNotice{})
		return out, true, err
	}
	out, err := c.decide(ctx, a, d, "")
	return out, true, err
}

// A tap is what an answer given with the platform's own control names: a
// request still waiting and the decision on it, or the sender's own request
// that is already over. Neither is a tap that names nothing it may act on.
type tap struct {
	pending  *db.Approval
	decision Decision
	reason   string
	over     *db.Approval
}

// acts is whether the tap does anything: one that does not is never stored.
func (t tap) acts() bool { return t.pending != nil || t.over != nil }

// matchTap finds what an answer given with a control names, by id, code or
// the hash of a poll's option, before its message is stored. It reads under
// the session's lock, which EnsureSession took, so what it finds waiting is
// still waiting when the tap decides it. A poll vote changed after it decided
// its request names nothing: WhatsApp cannot take a poll back, and a person
// changing their vote is not changing the decision.
func matchTap(ctx context.Context, q Queries, teamID uuid.UUID, s db.Session, m Delivery) (tap, error) {
	ans := m.Answer
	pending, err := q.ListPendingApprovalsBySession(ctx, s.ID)
	if err != nil {
		return tap{}, fmt.Errorf("requests waiting in session %s: %w", s.ID, err)
	}
	for _, a := range pending {
		switch {
		case ans.ApprovalID != "" && a.ID.String() == ans.ApprovalID,
			ans.ApprovalID == "" && ans.Code != "" && strings.EqualFold(a.Code, ans.Code):
			return tap{pending: &a, decision: ans.Decision, reason: ans.Reason}, nil
		}
		if chosen, ok := pollChoice(a.Code, ans.Hashes); ok {
			return tap{pending: &a, decision: chosen}, nil
		}
	}

	// Answered, expired or ended already: said once, where it was tapped,
	// and only to its own person, so a tap naming someone else's request
	// learns nothing of it.
	if id, err := uuid.Parse(ans.ApprovalID); err == nil {
		a, err := q.GetApproval(ctx, db.GetApprovalParams{ID: id, TeamID: teamID})
		switch {
		case err == nil && a.Status != "pending" && a.RequestedFor != nil && *a.RequestedFor == m.UserID:
			return tap{over: &a}, nil
		case err != nil && !errors.Is(err, pgx.ErrNoRows):
			return tap{}, fmt.Errorf("request %s: %w", id, err)
		}
	}
	return tap{}, nil
}

// answerTap acts on what matchTap found: decides the request still waiting,
// or says the sender's own is over and takes its controls away.
func answerTap(ctx context.Context, c chat, t tap) (outcome, error) {
	switch {
	case t.pending != nil:
		return c.decide(ctx, *t.pending, t.decision, t.reason)
	case t.over != nil:
		n := ReplyNotice{Handle: c.m.Answer.Handle, Settled: true}
		if err := c.settling(ctx, *t.over, &n); err != nil {
			return outcome{}, err
		}
		return c.tell(ctx, t.over.RootRunID, over(*t.over), n)
	}
	return outcome{}, nil
}

// promptOf is the prompt the tapped message showed, as it was stored, for
// the notice settling a to redraw; nil for an answer typed or voted, or a tap
// on a platform that does not say which message it was, which redraw nothing
// stored, and for a prompt gone. It runs in the transaction that stores the
// tap, so an error here fails it, and the platform delivers the tap again.
func (c chat) promptOf(ctx context.Context, a db.Approval) (*Settled, error) {
	if c.m.Answer == nil || c.m.Answer.Message == "" {
		return nil, nil
	}
	row, err := c.q.GetApprovalPrompt(ctx, db.GetApprovalPromptParams{
		ChannelID: c.ch.ID, PostedRef: c.m.Answer.Message, RunID: a.RootRunID, ApprovalID: a.ID.String(),
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("the prompt that asked request %s: %w", a.ID, err)
	}
	return &Settled{Kind: "approval", Text: row.Text, Detail: row.Detail}, nil
}

// settling fills a notice that settles a's request with the prompt the
// tapped message showed and where each of its requests stands. It is called
// once a is decided, so a is among those over.
func (c chat) settling(ctx context.Context, a db.Approval, n *ReplyNotice) error {
	var err error
	if n.Original, err = c.promptOf(ctx, a); err != nil {
		return err
	}
	n.Standing, err = c.standing(ctx, n.Original)
	return err
}

// standing is where each request of the prompt a tap settles stands, read
// in the transaction that stores the tap, which holds the conversation every
// decision takes: one over, by id, to its outcome; one still waiting is left
// out, so the prompt is redrawn with its buttons. Nil for no prompt, one
// whose requests do not read, or none over, which settles the whole prompt
// as before. Never an empty map: Standing is omitempty, so one would be
// read back as nil, settling everything, and none over cannot follow a
// decision anyway.
func (c chat) standing(ctx context.Context, prompt *Settled) (map[string]string, error) {
	if prompt == nil {
		return nil, nil
	}
	// A prompt that does not read has no requests to read.
	var p approval.Prompt
	_ = json.Unmarshal(prompt.Detail, &p)
	ids := make([]uuid.UUID, 0, len(p.Requests))
	for _, r := range p.Requests {
		if id, err := uuid.Parse(r.ID); err == nil {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := c.q.ListApprovalsByIDs(ctx, db.ListApprovalsByIDsParams{TeamID: c.ch.TeamID, Ids: ids})
	if err != nil {
		return nil, fmt.Errorf("where the prompt's requests stand: %w", err)
	}
	standing := make(map[string]string, len(rows))
	for _, a := range rows {
		if a.Status != "pending" {
			standing[a.ID.String()] = over(a)
		}
	}
	if len(standing) == 0 {
		return nil, nil
	}
	return standing, nil
}

// pollChoice is the decision a poll vote makes on the request with this code:
// the options are hashed as the platform hashes them.
func pollChoice(code string, hashes [][]byte) (Decision, bool) {
	opts := PollOptions(code)
	for _, h := range hashes {
		for i, o := range opts {
			sum := sha256.Sum256([]byte(o))
			if bytes.Equal(h, sum[:]) {
				if i == 0 {
					return Approve, true
				}
				return Decline, true
			}
		}
	}
	return "", false
}

const waitsForApprover = "This one waits for an approver, who answers it on the dashboard."

// decide answers one request for the sender, in the transaction that stored
// their message, which holds the conversation's session. Only the person it
// was asked for answers it here, and only when they may approve their own.
func (c chat) decide(ctx context.Context, a db.Approval, d Decision, reason string) (outcome, error) {
	handle := ReplyNotice{}
	if c.m.Answer != nil {
		handle.Handle = c.m.Answer.Handle
	}
	if a.RequestedFor == nil || *a.RequestedFor != c.m.UserID {
		handle.Private = true
		return c.tell(ctx, a.RootRunID, "Only the person this was asked for can answer it here.", handle)
	}
	maySelf, err := c.maySelf(ctx)
	if err != nil {
		return outcome{}, err
	}
	if !approval.AsksInChat(a.RequireOther, maySelf) {
		handle.Private = true
		return c.tell(ctx, a.RootRunID, waitsForApprover, handle)
	}
	if d == DeclineAsk {
		form := approval.PromptRequest{ID: a.ID.String(), Code: a.Code, Tool: a.Tool, Summary: a.Summary, ExpiresAt: a.ExpiresAt, Ask: true}
		handle.Form, handle.Private = &form, true
		return c.tell(ctx, a.RootRunID, "Why decline "+approval.ToolName(a.Tool)+"?", handle)
	}

	// a was read as pending in this transaction, which holds the session
	// every writer of a request takes first (a person deciding elsewhere,
	// the sweep, a tree ending), so it is still pending: nothing to lock.
	held := a
	handle.Settled = true

	status, scope, via, by, why := "denied", "once", "channel", &c.m.UserID, optional(reason)
	switch d {
	case Approve:
		status = "approved"
	case ApproveRun:
		status, scope = "approved", "run"
	case Decline, DeclineAsk:
		// DeclineAsk opened its form above; what comes back is a Decline.
	}
	expired := !time.Now().Before(held.ExpiresAt)
	params := db.DecideApprovalParams{
		ID: held.ID, TeamID: held.TeamID, Status: status, DecidedBy: by, DecidedVia: &via,
		DecisionScope: &scope, Reason: why,
	}
	if expired {
		sweep := "sweep"
		params = db.DecideApprovalParams{ID: held.ID, TeamID: held.TeamID, Status: "expired", DecidedVia: &sweep}
	}
	decided, err := c.q.DecideApproval(ctx, params)
	if err != nil {
		return outcome{}, fmt.Errorf("answer request %s: %w", held.ID, err)
	}
	if err := c.q.AppendDecidedEvents(ctx, []uuid.UUID{decided.ID}); err != nil {
		return outcome{}, fmt.Errorf("record the answer to request %s: %w", decided.ID, err)
	}
	if err := c.settling(ctx, decided, &handle); err != nil {
		return outcome{}, err
	}
	out, err := c.tell(ctx, decided.RootRunID, over(decided), handle)
	if err != nil {
		return outcome{}, err
	}
	out.decided = decided.RootRunID
	row, err := c.q.RequeueAnswered(ctx, decided.RootRunID)
	switch {
	case err == nil:
		out.requeued = append(out.requeued, row)
	case !errors.Is(err, pgx.ErrNoRows):
		return outcome{}, fmt.Errorf("queue run %s again: %w", decided.RootRunID, err)
	}
	return out, nil
}

func (c chat) maySelf(ctx context.Context) (bool, error) {
	may, err := c.q.MemberMay(ctx, db.MemberMayParams{TeamID: c.ch.TeamID, UserID: c.m.UserID, Action: "approval:self"})
	if err != nil {
		return false, fmt.Errorf("may %s approve their own: %w", c.m.UserID, err)
	}
	return may, nil
}

// tell queues the brain's notice about this message, on the run that asked.
func (c chat) tell(ctx context.Context, runID uuid.UUID, text string, n ReplyNotice) (outcome, error) {
	var detail []byte
	if len(n.Handle) > 0 || n.Private || n.Settled || n.Form != nil {
		raw, err := json.Marshal(n)
		if err != nil {
			return outcome{}, fmt.Errorf("encode the notice: %w", err)
		}
		detail = raw
	}
	if _, err := c.q.InsertNotice(ctx, db.InsertNoticeParams{
		TeamID: c.ch.TeamID, RunID: runID, SessionID: c.s.ID, ChannelID: c.ch.ID,
		MessageID: c.message, Text: text, Detail: detail,
	}); err != nil {
		return outcome{}, fmt.Errorf("tell the answer to message %s: %w", c.message, err)
	}
	return outcome{notice: c.message}, nil
}

// over is where a request stands once it is not waiting, as a sentence.
func over(a db.Approval) string {
	name := approval.ToolName(a.Tool)
	switch a.Status {
	case "approved":
		if a.DecisionScope != nil && *a.DecisionScope == "run" {
			return "Approved for this run: " + name + "."
		}
		return "Approved: " + name + "."
	case "denied":
		return "Declined: " + name + "."
	case "expired":
		return "That request for " + name + " expired before it was answered."
	default:
		return "That request for " + name + " is no longer waiting."
	}
}

func (d Decision) word() string {
	if d == Decline {
		return "no"
	}
	return "yes"
}

func optional(s string) *string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	if r := []rune(s); len(r) > 1000 {
		s = string(r[:1000])
	}
	return &s
}

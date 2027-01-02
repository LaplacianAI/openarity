package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/access"
	"github.com/LaplacianAI/openarity/apps/brain/internal/names"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

const (
	// AskToolName asks the person something the run cannot go on without,
	// and waits for their answer.
	AskToolName = "ask"

	// questionsPerRun is how often one run asks before it must decide for
	// itself: past it, it is asking what it could work out.
	questionsPerRun = 3
	// maxQuestion is one question, short enough to read in a chat.
	maxQuestion = 1000

	questionAskedTop = "Asked: your question is sent to them as you wrote it. End your turn now, saying at most a " +
		"line of why you ask; do not write the question again. Do not try another way meanwhile: you are " +
		"told their answer when they reply, and carry on from here."
	questionAskedDeep = "Asked: your question reaches them as you wrote it, through the agent that asked you. End your " +
		"turn now, saying at most a line of why you ask. Do not try another way meanwhile: you are told their " +
		"answer when they reply, and carry on from here."
	questionAskedAgain = "This call already asked them. End your turn: you are told their answer when they reply."

	// What a resumed run is told of a question.
	questionAnswered = "You asked: %s\nThey answered: %s"
	// Of an answer by somebody else than the person asked, which may be no
	// answer: who, whom it asked, what they wrote, and who again.
	questionAnsweredByOther = "You asked: %s\n%s answered, not %s, whom you asked: %q\nIf this answers it, go on. If it does " +
		"not, reply to %s, and ask again: that is not counted towards the questions you may ask."
	// Of one that a "stop" ended, which answers nothing.
	questionStopped = "You asked: %s\nNobody will answer: someone in this chat told you to stop. Do not ask again, and do nothing " +
		"more here. Say what you have not done."
	questionExpired = "You asked: %s\nNobody answered in time. Decide for yourself, or say in your answer what you need from them."
)

// QuestionStore is what asking a person takes: the question kept, unless
// the run has asked most already (full).
type QuestionStore interface {
	PersonReach
	AskQuestion(ctx context.Context, arg db.InsertQuestionParams, most int64) (q db.InsertQuestionRow, full bool, err error)
}

// askTool is the tool. With no store, as in a replay, it is a stand-in that
// asks nobody.
type askTool struct {
	store QuestionStore
	run   db.Run
	ttl   time.Duration
	note  func(ctx context.Context, kind string, payload any) (int32, error)
	// says is the run's reply, which has nothing left to say once it asked;
	// nil for a run that holds none.
	says *replying
}

func (a *askTool) tool() agent.Tool {
	return agent.Tool{
		Name: AskToolName,
		Description: fmt.Sprintf("Ask the person something you cannot go on without and cannot find out yourself: "+
			"a choice that is theirs, or something only they know. Your work stops until they answer; "+
			"then you carry on from here with their answer. Ask one clear question, with the options when "+
			"there are some. Do not ask what you could decide or look up, nor for permission to call a "+
			"tool: a call that needs it asks for you. At most %d in this task.", questionsPerRun),
		Schema: json.RawMessage(fmt.Sprintf(`{"type":"object","properties":{`+
			`"question":{"type":"string","maxLength":%d,"description":"the question, as they will read it"}},`+
			`"required":["question"],"additionalProperties":false}`, maxQuestion)),
		Invoke: a.invoke,
	}
}

func (a *askTool) invoke(ctx context.Context, raw json.RawMessage) (string, error) {
	var in struct {
		Question string `json:"question"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return "", fmt.Errorf("the arguments are not what %s takes, a question: %w", AskToolName, err)
	}
	if a.store == nil {
		return "", errors.New("nothing was asked: this run has nobody to ask")
	}
	question, err := questionText(in.Question)
	if err != nil {
		return "", err
	}
	call, err := callOf(ctx)
	if err != nil {
		return "", fmt.Errorf("nothing was asked: %w", err)
	}
	q, full, err := a.store.AskQuestion(context.WithoutCancel(ctx), db.InsertQuestionParams{
		RunID: a.run.ID, CallID: call, Question: question, TtlSeconds: a.ttl.Seconds(),
	}, questionsPerRun)
	switch {
	case err == nil && full:
		return "", fmt.Errorf("you have asked %d questions in this task, the most it asks; decide for yourself, "+
			"or say in your answer what you need from them", questionsPerRun)
	case errors.Is(err, pgx.ErrNoRows):
		return "", errors.New("nothing was asked: this run is no longer running")
	case err != nil:
		return "", fmt.Errorf("nothing was asked: %w", err)
	}
	if a.says != nil && q.Status == "pending" {
		a.says.waitsOnPerson()
	}
	if q.Question != question || q.Status != "pending" {
		return "", toModel(questionAskedAgain)
	}
	// The question is kept, so the run waits whether or not its event is
	// written: the event is how the dashboard shows it at once, and the
	// waiting message carries it all the same. A call asked again was noted
	// the first time.
	if q.Inserted {
		_, _ = a.note(ctx, "asked", stream.Asked{
			ToolCallID: call, QuestionID: q.ID.String(), Agent: a.run.AgentName, Question: question,
		})
	}
	if !isTopLevel(a.run) {
		return "", toModel(questionAskedDeep)
	}
	return "", toModel(questionAskedTop)
}

// questionText is a question as the person reads it: cleaned as a reply is,
// and one short message.
func questionText(s string) (string, error) {
	q, err := replyText(s, "")
	if err != nil {
		return "", errors.New("there is no question to ask; write what you need to know")
	}
	if n := len([]rune(q)); n > maxQuestion {
		return "", fmt.Errorf("that is %d characters; a question is %d at most, so ask the one thing you need", n, maxQuestion)
	}
	return q, nil
}

// WithQuestions gives a run whose tree can reach its person ask, through s:
// a chat's or the dashboard's, and a schedule's or a watcher's, whose owner
// is asked in their chat. Without it no run is given ask.
func (b *Builder) WithQuestions(s QuestionStore) *Builder {
	b.questions = s
	return b
}

// askFor is the tool for a run whose tree reaches its person, a delegate's
// as its root's, or why it cannot have it: a pattern that plans every call
// before making one cannot wait for an answer. A replay holds a stand-in
// wherever a run might, as it has nobody to ask.
func (b *Builder) askFor(run db.Run, l Lineage, reach db.GetReplyReachRow, ttl time.Duration, pattern agent.PatternName, inBackground bool, says *replying) (agent.Tool, bool, *Unavailable) {
	if b.replay {
		return (&askTool{run: run}).tool(), true, nil
	}
	if b.questions == nil || b.noteSeq == nil || !reach.Asks {
		return agent.Tool{}, false, nil
	}
	if inBackground {
		// As Claude Code's background agents: a question needs a turn the
		// person reads, and nobody reads this run's.
		return agent.Tool{}, false, &Unavailable{Name: AskToolName, Reason: "it runs in the background, where nobody reads its turn to answer"}
	}
	if pattern == agent.PatternReWOO {
		return agent.Tool{}, false, &Unavailable{Name: AskToolName, Reason: "it waits for the person's answer, which this pattern cannot wait for"}
	}
	a := &askTool{
		store: b.questions, run: run, ttl: ttl, says: says,
		note: func(ctx context.Context, kind string, p any) (int32, error) {
			return b.noteSeq(ctx, run.ID, l.Worker, kind, p)
		},
	}
	return a.tool(), true, nil
}

// questionsEnded is what a resumed run is told of its questions that ended,
// and the questions it told. The answer is the person's own words, in the
// conversation the run answers, so it is told as they wrote it.
func (e *Executor) questionsEnded(ctx context.Context, runID uuid.UUID) ([]string, []uuid.UUID, error) {
	ended, err := e.store.ListUntoldQuestions(ctx, runID)
	if err != nil {
		return nil, nil, fmt.Errorf("reading what run %s's questions came to: %w", runID, err)
	}
	var (
		parts []string
		ids   []uuid.UUID
	)
	for _, row := range ended {
		q := row.Question
		ids = append(ids, q.ID)
		asked := oneLine(q.Question)
		if q.Status == "answered" && q.Answer != nil {
			answer, _ := clip(*q.Answer) // whether it was clipped says nothing to the model
			if row.ByOther {
				who := calledOr(row.Answerer, "somebody else here")
				parts = append(parts, fmt.Sprintf(questionAnsweredByOther, asked, who, calledOr(row.AskedOf, "the person"), answer, who))
				continue
			}
			parts = append(parts, fmt.Sprintf(questionAnswered, asked, answer))
			continue
		}
		if q.Status == "cancelled" { // and the run goes on, so by a "stop"
			parts = append(parts, fmt.Sprintf(questionStopped, asked))
			continue
		}
		// Expired: no answer came.
		parts = append(parts, fmt.Sprintf(questionExpired, asked))
	}
	return parts, ids, nil
}

// calledOr is a name as a model is shown it, or what stands for one not known.
func calledOr(name, unknown string) string {
	if name = names.CleanName(name); name == "" {
		return unknown
	}
	return name
}

// answerableBy names who can answer a question, by the level its work is
// open to.
func answerableBy(level string) string {
	switch access.Level(level) {
	case access.Everyone:
		return "anyone on the team"
	case access.Members:
		return "members and admins"
	case access.Admins:
		return "admins"
	}
	return "admins"
}

// questionNotTheirs is what a run is told of a question its agent waits on
// in the same conversation, from other work, whose answer its person's
// message may have been meant as and cannot be. "" for none.
func (e *Executor) questionNotTheirs(ctx context.Context, run uuid.UUID) (string, error) {
	q, err := e.store.QuestionNotTheirs(ctx, run)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("reading what run %s's agent asks here: %w", run, err)
	}
	return fmt.Sprintf("[In this chat you wait for an answer to your question to %s: %q %s cannot answer it, by their role "+
		"here; %s can. If their message is meant as the answer, tell them so and who can, and do not act on it. Else leave it unsaid.]",
		calledOr(q.AskedOf, "somebody else"), oneLine(q.Question), calledOr(q.Writer, "The person you are working for"), answerableBy(q.OpenTo)), nil
}

package gateway

import (
	"context"
	"errors"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

const (
	chatPeopleWorkflow = "openarity.gateway.chat-people"
	chatPeopleSchedule = "gateway-chat-people"
	// A minute after an agent first works in a chat, its people are known.
	chatPeopleCron = "15 * * * * *"
)

type chatPeopleJob struct{ reader *ChatReader }

// ChatPeopleJob reads, every minute, who is in the chats agents work in.
func ChatPeopleJob(r *ChatReader) chatPeopleJob { return chatPeopleJob{reader: r} }

func (chatPeopleJob) Name() string { return "gateway.chat-people" }

func (j chatPeopleJob) Register(d dbos.Context) ([]dbos.ScheduleSpec, error) {
	if j.reader == nil {
		return nil, errors.New("the chat people job has no reader, so nobody in a chat would be known until they write")
	}
	dbos.RegisterWorkflow(d, j.sweep, dbos.WithWorkflowName(chatPeopleWorkflow))
	// No backfill: a missed tick has no work of its own.
	return []dbos.ScheduleSpec{{
		ScheduleName: chatPeopleSchedule, Schedule: chatPeopleCron,
		WorkflowName: chatPeopleWorkflow, AutomaticBackfill: false,
	}}, nil
}

func (j chatPeopleJob) sweep(ctx dbos.Context, in dbos.ScheduledWorkflowInput) (string, error) {
	return dbos.RunAsStep(ctx, func(sctx context.Context) (string, error) {
		_, err := j.reader.ReadDue(sctx)
		return in.ScheduledTime.UTC().Format(time.RFC3339), err
	})
}

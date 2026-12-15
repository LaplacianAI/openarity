package gateway

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

const (
	PendingCap     = 50
	displayNameMax = 64
)

type Senders interface {
	FindChannelSender(ctx context.Context, arg db.FindChannelSenderParams) (uuid.UUID, error)
	RecordPendingSender(ctx context.Context, arg db.RecordPendingSenderParams) (int64, error)
	NoteWaitingSender(ctx context.Context, arg db.NoteWaitingSenderParams) (int64, error)
}

func ResolveSender(
	ctx context.Context, s Senders, channelID uuid.UUID, a Answering, in Inbound,
) (uuid.UUID, bool, error) {
	userID, err := s.FindChannelSender(ctx, db.FindChannelSenderParams{
		ChannelID: channelID,
		SenderRef: in.Author.Ref,
	})
	if err == nil {
		return userID, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, false, err
	}

	// Only a stranger who asked the bot is waiting for anything. In a group
	// a bot may be sent every message, and queueing everyone who spoke would
	// fill the queue with people who never asked; a bot is never queued.
	if !addressed(a, in.Session.Kind, in) {
		return uuid.Nil, false, nil
	}

	_, err = s.RecordPendingSender(ctx, db.RecordPendingSenderParams{
		ChannelID:  channelID,
		SenderRef:  in.Author.Ref,
		SenderName: CleanName(in.Author.DisplayName),
		Cap:        PendingCap,
	})
	if err != nil {
		return uuid.Nil, false, err
	}

	return uuid.Nil, false, nil
}

// CleanName is a name as a channel gives it, a sender's or a mention's,
// made one to keep and show.
//
// What does not decode becomes a space, and the rest a db.Name: on one line,
// nothing in it that hides text, a joiner or a selector it is written with
// kept (a Persian "نیم‌رخ" keeps its non-joiner). It is cut by db.CutName to
// displayNameMax characters, so it never ends in a space, or in a joiner
// left with nothing to join. Blank is asked last, as the cut can leave only
// what shows as nothing: such a name is empty, so a caller's word for nobody
// is used.
//
// Other characters that show as nothing, a zero-width space, stay inside a
// name. A sender is told apart by their ref, not their name, and anyone can
// take any name by writing it plainly, so an invisible character lets a
// stranger pass for no one they could not pass for already.
func CleanName(raw string) string {
	cleaned := db.Name(strings.Map(func(r rune) rune {
		if r == utf8.RuneError {
			return ' '
		}
		return r
	}, raw))
	cleaned = db.CutName(cleaned, displayNameMax)
	if db.Blank(cleaned) {
		return ""
	}
	return cleaned
}

// AnsweringOf is what a stored channel says about which messages ask it.
func AnsweringOf(ch db.Channel) Answering {
	a := Answering{Where: AnswersIn(ch.AnswersIn)}
	if ch.TriggerWord != nil {
		a.Trigger = *ch.TriggerWord
	}
	return a
}

// TellWaiting writes the notice telling a sender nobody has let in that they
// are waiting, the first time in this wait that they ask the bot. It is
// called after ResolveSender queued them: a sender dropped at the cap has no
// pending row, and so no notice. Reports the notice written, if one was.
func TellWaiting(ctx context.Context, s Senders, ch db.Channel, in Inbound) (int64, bool, error) {
	if !ch.NotifyStrangers || !addressed(AnsweringOf(ch), in.Session.Kind, in) {
		return 0, false, nil
	}
	id, err := s.NoteWaitingSender(ctx, db.NoteWaitingSenderParams{
		TeamID:      ch.TeamID,
		ChannelID:   ch.ID,
		SenderRef:   in.Author.Ref,
		SessionRef:  in.Session.Ref,
		SessionKind: string(in.Session.Kind),
		MessageRef:  in.ExternalID,
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return 0, false, nil
	case err != nil:
		return 0, false, err
	}
	return id, true, nil
}

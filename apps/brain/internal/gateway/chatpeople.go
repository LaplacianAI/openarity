package gateway

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/LaplacianAI/openarity/apps/brain/internal/names"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// Who is in a chat is kept from two places: whoever writes there, as they
// write (Receiver), and the platform, read in the background when an agent
// works there and the last read is over a day old. No message and no run
// waits on a read: until one is done, the list has those who have written.

const (
	// chatPeopleCap is the most people kept of one chat, so a stream of new
	// names cannot fill the table.
	chatPeopleCap = 1000
	// chatTitleMax is the most of a job title kept, and chatNameMax of a
	// chat's name, in characters.
	chatTitleMax = 200
	chatNameMax  = 128
	// chatsPerPass is how many chats one pass reads, each of another
	// channel, and lookupsPerPass how many accounts it asks about in one: a
	// minute's worth of the platform's rate, the rest a minute later.
	chatsPerPass   = 20
	lookupsPerPass = 50
	// lookupFailures is how many accounts of a pass may fail to be named: one
	// is that account's, but more is the platform refusing them all.
	lookupFailures = 3

	chatReadEvery = 24 * time.Hour
	chatReadRetry = time.Hour
	// chatReadFor bounds one chat's read, within the ten minutes it is
	// claimed for.
	chatReadFor = 2 * time.Minute
)

// ChatReadStore is where who is in a chat is kept.
type ChatReadStore interface {
	ClaimChatRead(ctx context.Context, arg db.ClaimChatReadParams) (db.ClaimChatReadRow, error)
	SaveChatMembers(ctx context.Context, arg db.SaveChatMembersParams) error
	ChatPeopleToName(ctx context.Context, arg db.ChatPeopleToNameParams) ([]string, error)
	NameChatPerson(ctx context.Context, arg db.NameChatPersonParams) error
	LeaveChatPersonUnnamed(ctx context.Context, arg db.LeaveChatPersonUnnamedParams) error
	FinishChatRead(ctx context.Context, arg db.FinishChatReadParams) error
	ScopesMissing(ctx context.Context, arg db.ScopesMissingParams) error
	WantRefusedChats(ctx context.Context, botID uuid.UUID) error
	ForgetLeftPeople(ctx context.Context) (int64, error)
	ForgetAsks(ctx context.Context) (int64, error)
}

// PeopleSource is a platform asked who is in a chat (Chats), or the process
// that holds its connection. People may list accounts it does not name; then
// Person says who one is. It may not name the chat; then ChatName does, for a
// ChatNameSource.
type PeopleSource interface {
	People(ctx context.Context, chat db.ClaimChatReadRow) (ChatListing, error)
	Person(ctx context.Context, chat db.ClaimChatReadRow, ref string) (ChatPerson, error)
}

// ChatNameSource is a PeopleSource that is asked what a chat is called on its
// own.
type ChatNameSource interface {
	ChatName(ctx context.Context, chat db.ClaimChatReadRow) (string, error)
}

// ChatReader reads who is in the chats agents work in.
type ChatReader struct {
	store     ChatReadStore
	source    PeopleSource
	providers []string
	// held, when set, is the only channels read: those whose connection
	// this process holds.
	held   func() []uuid.UUID
	logger *slog.Logger
}

// NewChatReader reads the chats of providers through source; of the channels
// in held alone, when it is not nil.
func NewChatReader(s ChatReadStore, source PeopleSource, providers []string, held func() []uuid.UUID, logger *slog.Logger) *ChatReader {
	return &ChatReader{store: s, source: source, providers: providers, held: held, logger: logger}
}

// ReadDue reads each chat that is due, and says how many it read. A chat
// whose platform refuses is logged, and may be read again in an hour; only
// the store failing is an error.
func (r *ChatReader) ReadDue(ctx context.Context) (int, error) {
	if _, err := r.store.ForgetLeftPeople(ctx); err != nil {
		return 0, fmt.Errorf("forget who left chats long ago: %w", err)
	}
	if _, err := r.store.ForgetAsks(ctx); err != nil {
		return 0, fmt.Errorf("forget who was asked long ago: %w", err)
	}
	var only []uuid.UUID
	if r.held != nil {
		// Never nil, which would be every channel.
		only = append([]uuid.UUID{}, r.held()...)
	}
	var done []uuid.UUID
	for range chatsPerPass {
		chat, err := r.store.ClaimChatRead(ctx, db.ClaimChatReadParams{Providers: r.providers, Skip: done, Channels: only})
		if errors.Is(err, pgx.ErrNoRows) {
			break
		}
		if err != nil {
			return len(done), fmt.Errorf("take a chat to read: %w", err)
		}
		done = append(done, chat.ChannelID)
		end := r.read(ctx, chat)
		if err := r.store.FinishChatRead(ctx, end); err != nil {
			return len(done), fmt.Errorf("finish reading chat %s: %w", chat.ID, err)
		}
		if chat.BotID != nil && end.MissingScopes != nil {
			if err := r.tellOthers(ctx, *chat.BotID, end.MissingScopes); err != nil {
				return len(done), fmt.Errorf("keep what the app of bot %s lacks: %w", *chat.BotID, err)
			}
		}
	}
	return len(done), nil
}

// tellOthers is what one chat's read says of the bot's others that were
// refused: what its app lacks it lacks in each, and once it reads one they are
// worth asking again.
func (r *ChatReader) tellOthers(ctx context.Context, bot uuid.UUID, missing []string) error {
	if len(missing) == 0 {
		return r.store.WantRefusedChats(ctx, bot)
	}
	return r.store.ScopesMissing(ctx, db.ScopesMissingParams{BotID: bot, MissingScopes: missing})
}

// Every reads what is due each time d passes, until ctx ends: for the process
// that holds connections, which runs no jobs.
func (r *ChatReader) Every(ctx context.Context, d time.Duration) {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if _, err := r.ReadDue(ctx); err != nil && ctx.Err() == nil {
				r.logger.ErrorContext(ctx, "gateway: reading who is in chats", "err", err)
			}
		}
	}
}

// read reads one chat, keeping what it learns as it goes, and says how that
// ended: done for a day, more accounts to name in a minute, or failed for an
// hour.
func (r *ChatReader) read(ctx context.Context, chat db.ClaimChatReadRow) (end db.FinishChatReadParams) {
	end = db.FinishChatReadParams{ID: chat.ID, WaitSeconds: chatReadRetry.Seconds()}
	ctx, cancel := context.WithTimeout(ctx, chatReadFor)
	defer cancel()
	defer func() {
		// What a platform answers is read here; a panic is a failed read.
		if p := recover(); p != nil {
			r.failed(ctx, chat, fmt.Errorf("%v", p))
		}
	}()

	list, err := r.source.People(ctx, chat)
	if err == nil && len(list.People) == 0 {
		// A bot asks of a chat it is in: nobody is no answer, and taken for
		// one it would have everyone leave.
		err = errors.New("the platform listed nobody")
	}
	if err != nil {
		if errors.Is(err, ErrGroupMessage) {
			end.Name, end.MissingScopes = chatNamed(GroupMessage), []string{}
		}
		return r.refused(ctx, chat, end, err)
	}
	if err := r.store.SaveChatMembers(ctx, membersOf(chat.ID, list.People, list.Everyone)); err != nil {
		return r.refused(ctx, chat, end, err)
	}
	end.Everyone = pgtype.Bool{Bool: list.Everyone, Valid: true}
	if chat.NameDue {
		end.Name = chatNamed(r.called(ctx, chat, list.Name))
	}

	more, err := r.name(ctx, chat)
	if err != nil {
		return r.refused(ctx, chat, end, err)
	}
	end.MissingScopes = []string{}
	if more {
		end.Wanted, end.WaitSeconds = true, 0
	} else {
		end.WaitSeconds = chatReadEvery.Seconds()
	}
	return end
}

// called is what the platform calls the chat: listed, what it said with who is
// there, or else asked for. One that will not say costs the name alone.
func (r *ChatReader) called(ctx context.Context, chat db.ClaimChatReadRow, listed string) string {
	asks, ok := r.source.(ChatNameSource)
	if listed != "" || !ok {
		return listed
	}
	name, err := asks.ChatName(ctx, chat)
	if err != nil && !errors.Is(err, ErrCannot) {
		r.logger.WarnContext(ctx, "gateway: what a chat is called could not be read; asked again with who is in it",
			"chat", chat.ID, "channel", chat.ChannelID, "err", err)
	}
	return name
}

// chatNamed is a chat's name as it is kept, on one line; null, which keeps the
// one it had, for none.
func chatNamed(raw string) *string {
	name := names.CutName(names.Shown(raw), chatNameMax)
	if name == "" {
		return nil
	}
	return &name
}

// refused is end for a read that failed with err: what the app must be given
// is kept when that is why, so a person can be told.
func (r *ChatReader) refused(ctx context.Context, chat db.ClaimChatReadRow, end db.FinishChatReadParams, err error) db.FinishChatReadParams {
	if missing := (*MissingScopes)(nil); errors.As(err, &missing) {
		end.MissingScopes = missing.Scopes
	}
	r.failed(ctx, chat, err)
	return end
}

// name asks who each account not named lately is, a pass's worth of them, and
// says whether there are more. One that fails is left for a day and the rest
// asked, so it never keeps those after it from being named.
func (r *ChatReader) name(ctx context.Context, chat db.ClaimChatReadRow) (more bool, err error) {
	refs, err := r.store.ChatPeopleToName(ctx, db.ChatPeopleToNameParams{ChatID: chat.ID, MaxRows: lookupsPerPass + 1})
	if err != nil {
		return false, err
	}
	if more = len(refs) > lookupsPerPass; more {
		refs = refs[:lookupsPerPass]
	}
	failed := 0
	for _, ref := range refs {
		p, err := r.source.Person(ctx, chat, ref)
		if errors.Is(err, ErrCannot) {
			// A platform that names people only as it lists them.
			return false, nil
		}
		if err != nil {
			if missing := (*MissingScopes)(nil); ctx.Err() != nil || errors.Is(err, ErrRateLimited) || errors.As(err, &missing) {
				// Nothing to do with this account.
				return false, err
			}
			if err := r.store.LeaveChatPersonUnnamed(ctx, db.LeaveChatPersonUnnamedParams{ChatID: chat.ID, SenderRef: ref}); err != nil {
				return false, err
			}
			if failed++; failed == lookupFailures {
				return false, fmt.Errorf("%d accounts could not be named, the last: %w", failed, err)
			}
			r.logger.WarnContext(ctx, "gateway: someone in a chat could not be named; asked again in a day",
				"chat", chat.ID, "channel", chat.ChannelID, "err", err)
			continue
		}
		if err := r.store.NameChatPerson(ctx, db.NameChatPersonParams{
			ChatID: chat.ID, SenderRef: ref, Name: names.CleanName(p.Name), Title: cleanTitle(p.Title), IsBot: p.Bot, Gone: p.Gone,
		}); err != nil {
			return false, err
		}
	}
	return more, nil
}

func (r *ChatReader) failed(ctx context.Context, chat db.ClaimChatReadRow, err error) {
	r.logger.WarnContext(ctx, "gateway: who is in a chat could not be read; those who wrote there are known",
		"chat", chat.ID, "channel", chat.ChannelID, "provider", chat.Provider, "err", err)
}

// membersOf is people as they are saved, each account once.
func membersOf(chat uuid.UUID, people []ChatPerson, everyone bool) db.SaveChatMembersParams {
	out := db.SaveChatMembersParams{ChatID: chat, Everyone: everyone}
	seen := map[string]bool{}
	for _, p := range people {
		if p.Ref == "" || len(p.Ref) > SenderRefMax || seen[p.Ref] || p.Gone {
			continue
		}
		seen[p.Ref] = true
		out.Refs = append(out.Refs, p.Ref)
		out.MentionRefs = append(out.MentionRefs, p.MentionRef)
		out.Names = append(out.Names, names.CleanName(p.Name))
		out.Titles = append(out.Titles, cleanTitle(p.Title))
		out.Bots = append(out.Bots, p.Bot)
		out.Named = append(out.Named, p.Named)
	}
	return out
}

func cleanTitle(raw string) string { return names.CutName(names.Shown(raw), chatTitleMax) }

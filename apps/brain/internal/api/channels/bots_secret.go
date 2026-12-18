package channels

import (
	"context"
	"errors"
	"maps"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// defaultSecretTimeout bounds a bot's secret read and write, which run with
// its channel and number held: a slow secret store holds up other changes
// of the channel for no longer than this, never its messages. A handler's
// secretTimeout is this unless a test shortens it.
const defaultSecretTimeout = 5 * time.Second

// secretStoreError is the secret store refusing a bot's credentials, which
// undoes the bot's change in the database.
type secretStoreError struct{ err error }

func (e *secretStoreError) Error() string { return "the secret store: " + e.err.Error() }
func (e *secretStoreError) Unwrap() error { return e.err }

// errNoSigningSecret is a bot whose kept secret has no signing secret, sent
// new credentials without one.
var errNoSigningSecret = errors.New("the bot has no signing secret")

// secretWrite is a bot's secret written before its row commits, in one
// write (a store that keeps a path as one secret would keep only the last
// of several), with the channel held. For a change, prev is the bot's
// secret read first under the same hold, so what is kept and what is put
// back are never another change's.
type secretWrite struct {
	provider      string
	team, channel uuid.UUID
	// id is the bot's: a change's from the start, an added bot's once the
	// database gives it one.
	id     uuid.UUID
	creds  map[string]string
	change bool
	// signing is whether creds carry their signing secret; a change sent
	// none keeps prev's.
	signing bool
	prev    gateway.Credentials
	// tried is whether the write was made, so a commit that fails after it
	// is undone.
	tried bool
}

func (w *secretWrite) target() botTarget { return botTarget{w.provider, w.team, w.id} }

// resolve takes what a change keeps from the bot's secret before it: its
// signing secret, unless a new one was sent.
func (w *secretWrite) resolve(prev gateway.Credentials) error {
	w.prev = prev
	if w.signing {
		return nil
	}
	if prev[gateway.KeySigning] == "" {
		return errNoSigningSecret
	}
	w.creds[gateway.KeySigning] = prev[gateway.KeySigning]
	return nil
}

// keepSecret is the guard's After for w: within h.secretTimeout, a change
// reads the bot's secret and resolves w against it, then w is written.
func (h *handler) keepSecret(ctx context.Context, w *secretWrite) func(db.Bot) error {
	return func(b db.Bot) error {
		ctx, cancel := context.WithTimeout(ctx, h.secretTimeout)
		defer cancel()
		w.id = b.ID
		if w.change {
			prev, err := h.readSecret(ctx, w.target())
			if err != nil {
				return &secretStoreError{err: err}
			}
			if err := w.resolve(prev); err != nil {
				return err
			}
		}
		w.tried = true
		if err := h.secrets.PutAll(ctx, gateway.BotSecretPath(w.team, w.id), w.creds); err != nil {
			return &secretStoreError{err: err}
		}
		return nil
	}
}

// undoWrite takes back a secret written for a bot whose row did not commit.
// An added bot's is deleted: no other request knows its id. A change's old
// secret is put back with the channel held again, and only while the
// secret is still the one this change wrote: a second change that read it
// meanwhile and committed keeps its own. An old secret that held no key is
// deleted rather than written empty. Logged when it cannot be done.
//
// A commit whose reply was lost after the database committed reads as a
// failure here too, and is undone: the row then names the new credentials
// beside the old secret until they are sent again.
func (h *handler) undoWrite(ctx context.Context, w *secretWrite) {
	if !w.tried {
		return
	}
	ctx, cancel := detached(ctx)
	defer cancel()
	path := gateway.BotSecretPath(w.team, w.id)
	var err error
	if !w.change {
		err = h.secrets.Delete(ctx, path)
	} else {
		err = h.store.HoldChannelForBots(ctx, w.channel, func(ctx context.Context) error {
			now, err := h.readSecret(ctx, w.target())
			switch {
			case err != nil:
				return err
			case !maps.Equal(now, gateway.Credentials(w.creds)):
				return nil
			case len(w.prev) == 0:
				return h.secrets.Delete(ctx, path)
			}
			return h.secrets.PutAll(ctx, path, w.prev)
		})
	}
	if err != nil {
		h.logger.ErrorContext(ctx, "a bot's secret is left as its uncommitted write made it", "bot_id", w.id, "error", err)
	}
}

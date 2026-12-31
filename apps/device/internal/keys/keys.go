// Package keys keeps what this computer is linked with in the system's own safe
// place: the Keychain on a Mac, the credential manager on Windows, the secret
// service on Linux. It is in no file and in no log.
package keys

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/zalando/go-keyring"
)

// Link is the team this computer is linked to, and its key there.
type Link struct {
	Server string `json:"server"`
	Team   string `json:"team"`
	Device string `json:"device"` // the name it was linked under
	Key    string `json:"key"`
}

// String leaves the key out, so that no log gets one by mistake.
func (l Link) String() string { return l.Device + ", linked to " + l.Team + " at " + l.Server }

// GoString is the same for %#v.
func (l Link) GoString() string { return l.String() }

// LogValue is the same for a log that writes each field.
func (l Link) LogValue() slog.Value { return slog.StringValue(l.String()) }

// ErrNone is a computer that is not linked.
var ErrNone = errors.New("this computer is not linked")

const service, account = "Openarity", "link"

// Load is the link this computer has, or ErrNone.
func Load() (Link, error) {
	s, err := get(account)
	if errors.Is(err, keyring.ErrNotFound) {
		return Link{}, ErrNone
	}
	if err != nil {
		return Link{}, fmt.Errorf("reading this computer's key: %w", err)
	}
	var l Link
	if err := json.Unmarshal([]byte(s), &l); err != nil || l.Key == "" || l.Server == "" {
		return Link{}, ErrNone // what stands there is no link
	}
	return l, nil
}

// Save keeps a link in place of the one there was.
func Save(l Link) error {
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	if err := give(account, string(b)); err != nil {
		return fmt.Errorf("keeping this computer's key: %w", err)
	}
	return nil
}

// Forget takes the link away. That there is none is as good.
func Forget() error {
	if err := drop(account); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return fmt.Errorf("forgetting this computer's key: %w", err)
	}
	return nil
}

// asks is held by whoever asks the system's safe place something: one thing at a time.
var asks sync.Mutex

func get(account string) (string, error) {
	asks.Lock()
	defer asks.Unlock()
	return keyring.Get(service, account)
}

func give(account, what string) error {
	asks.Lock()
	defer asks.Unlock()
	return keyring.Set(service, account, what)
}

func drop(account string) error {
	asks.Lock()
	defer asks.Unlock()
	return keyring.Delete(service, account)
}

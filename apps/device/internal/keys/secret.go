package keys

import (
	"errors"
	"fmt"
	"log/slog"

	"github.com/zalando/go-keyring"
)

// Secret is a key of a provider that they chose. Printed it is not there.
type Secret string

func (Secret) String() string       { return "a key" }
func (Secret) GoString() string     { return "a key" }
func (Secret) LogValue() slog.Value { return slog.StringValue("a key") }

// Last is its last four letters, by which they know it again. Of a short one that would be
// too much.
func (s Secret) Last() string {
	if len(s) < 16 {
		return ""
	}
	return string(s[len(s)-4:])
}

// of is the account that a provider's key is kept under.
func of(provider string) string { return "provider " + provider }

// Give keeps a provider's key in place of the one there was.
func Give(provider string, key Secret) error {
	if err := give(of(provider), string(key)); err != nil {
		return fmt.Errorf("keeping the key: %w", err)
	}
	return nil
}

// Of is a provider's key, or none.
func Of(provider string) (Secret, error) {
	s, err := get(of(provider))
	if errors.Is(err, keyring.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("reading the key: %w", err)
	}
	return Secret(s), nil
}

// Drop takes a provider's key away. That there is none is as good.
func Drop(provider string) error {
	if err := drop(of(provider)); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return fmt.Errorf("forgetting the key: %w", err)
	}
	return nil
}

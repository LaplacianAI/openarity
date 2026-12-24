package auth

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"testing"
)

func TestADeviceSecretIsLookedUpByTheHashItWasStoredUnder(t *testing.T) {
	t.Parallel()
	for _, prefix := range []string{DevicePass, DeviceKey} {
		secret, stored := NewDeviceSecret(prefix)
		if !strings.HasPrefix(secret, prefix) {
			t.Errorf("the secret %q does not start with %q", secret[:4], prefix)
		}
		if bytes.Contains(stored, []byte(secret[4:])) || len(stored) != sha256.Size {
			t.Errorf("what is stored for a %s secret is not its SHA-256", prefix)
		}
		got, ok := HashDeviceSecret(prefix, secret)
		if !ok || !bytes.Equal(got, stored) {
			t.Errorf("a %s secret is not found by its stored hash (ok %v)", prefix, ok)
		}
	}
}

func TestEveryDeviceSecretIsNew(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for range 100 {
		s, _ := NewDeviceSecret(DeviceKey)
		if seen[s] {
			t.Fatal("the same secret twice")
		}
		seen[s] = true
	}
}

// A key is never taken where a pass is asked for, nor a pass as a key: the
// two open different things.
func TestAStringOfAnotherFormIsNoDeviceSecret(t *testing.T) {
	t.Parallel()
	key, _ := NewDeviceSecret(DeviceKey)
	pass, _ := NewDeviceSecret(DevicePass)
	for name, c := range map[string]struct{ prefix, secret string }{
		"nothing":               {DeviceKey, ""},
		"the prefix alone":      {DeviceKey, DeviceKey},
		"a pass as a key":       {DeviceKey, pass},
		"a key as a pass":       {DevicePass, key},
		"one letter short":      {DeviceKey, key[:len(key)-1]},
		"one letter long":       {DeviceKey, key + "A"},
		"no prefix":             {DeviceKey, key[len(DeviceKey):]},
		"an access token":       {DeviceKey, "eyJhbGciOiJSUzI1NiJ9.e30.c2ln"},
		"the prefix in capital": {DeviceKey, "OAD_" + key[len(DeviceKey):]},
	} {
		if hash, ok := HashDeviceSecret(c.prefix, c.secret); ok || hash != nil {
			t.Errorf("%s was taken for a secret", name)
		}
	}
}

func TestAChallengeIsTheHashOfTheSecretBehindIt(t *testing.T) {
	t.Parallel()
	verifier := strings.Repeat("v", 43)
	want := sha256.Sum256([]byte(verifier))
	sent, ok := ParseChallenge(base64.RawURLEncoding.EncodeToString(want[:]))
	if !ok || !bytes.Equal(sent, want[:]) {
		t.Fatalf("a challenge the app sends does not read (ok %v)", ok)
	}
	if got, ok := ChallengeOf(verifier); !ok || !bytes.Equal(got, sent) {
		t.Errorf("the verifier is not behind its own challenge (ok %v)", ok)
	}
	if other, _ := ChallengeOf(strings.Repeat("w", 43)); bytes.Equal(other, sent) {
		t.Error("another secret is behind the same challenge")
	}
}

func TestAChallengeOrAVerifierOfTheWrongLengthIsRefused(t *testing.T) {
	t.Parallel()
	for name, s := range map[string]string{
		"nothing":             "",
		"31 bytes":            base64.RawURLEncoding.EncodeToString(make([]byte, 31)),
		"33 bytes":            base64.RawURLEncoding.EncodeToString(make([]byte, 33)),
		"padded":              base64.URLEncoding.EncodeToString(make([]byte, 32)),
		"standard base64":     strings.Repeat("+", 43),
		"bits past its bytes": strings.Repeat("A", 42) + "B",
	} {
		if _, ok := ParseChallenge(s); ok {
			t.Errorf("a challenge of %s was taken", name)
		}
	}
	for _, n := range []int{0, 42, 129} {
		if _, ok := ChallengeOf(strings.Repeat("v", n)); ok {
			t.Errorf("a verifier of %d characters was taken", n)
		}
	}
	if _, ok := ChallengeOf(strings.Repeat("v", 128)); !ok {
		t.Error("a verifier of 128 characters was refused")
	}
}

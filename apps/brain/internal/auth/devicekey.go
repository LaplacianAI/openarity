package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"
)

// A linked device's two credentials. A pass is good once and for a minute,
// and reaches the app through the browser on the same computer; a key is what
// the app keeps from then on. Each is 32 random bytes behind its prefix, so a
// plain SHA-256 is enough to store one: there is nothing to guess. The prefix
// says what was found to whoever finds one.
const (
	DevicePass = "oap_"
	DeviceKey  = "oad_"
)

// secretLen is how long 32 bytes are in base64url with no padding.
const secretLen = 43

// maxVerifier is the longest secret a challenge may be behind, as RFC 7636
// has it. The shortest is secretLen, for the same reason.
const maxVerifier = 128

// NewDeviceSecret is a new pass or key, by its prefix, and the hash to store.
func NewDeviceSecret(prefix string) (secret string, hash []byte) {
	b := make([]byte, sha256.Size)
	_, _ = rand.Read(b) // never fails: crypto/rand ends the program instead
	secret = prefix + base64.RawURLEncoding.EncodeToString(b)
	return secret, sum(secret)
}

// HashDeviceSecret is how a pass or a key is looked up. False is a string of
// another form, which no lookup would find.
func HashDeviceSecret(prefix, secret string) ([]byte, bool) {
	if !strings.HasPrefix(secret, prefix) || len(secret) != len(prefix)+secretLen {
		return nil, false
	}
	return sum(secret), true
}

// ParseChallenge reads the app's one-way check: the SHA-256 of a secret it
// keeps, in base64url with no padding.
func ParseChallenge(s string) ([]byte, bool) {
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	return b, err == nil && len(b) == sha256.Size
}

// ChallengeOf is the challenge a verifier, the secret the app kept, is
// behind. False is one too short to be a secret, or too long.
func ChallengeOf(verifier string) ([]byte, bool) {
	if len(verifier) < secretLen || len(verifier) > maxVerifier {
		return nil, false
	}
	return sum(verifier), true
}

func sum(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

package keys

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
)

// Each provider has a key of its own, and one that has none is no error. This computer's own
// key is another.
//
//nolint:paralleltest // the store is the process's
func TestAProvidersKeyIsKeptAndTakenAway(t *testing.T) {
	keyring.MockInit()
	is := func(provider string, want Secret) {
		t.Helper()
		if got, err := Of(provider); err != nil || got != want {
			t.Errorf("%s has %q (%v), want %q", provider, string(got), err, string(want))
		}
	}
	is("sarvam", "")
	for _, k := range [][2]string{{"sarvam", "one"}, {"openai", "two"}, {"sarvam", "three"}} {
		if err := Give(k[0], Secret(k[1])); err != nil {
			t.Fatal(err)
		}
	}
	is("sarvam", "three")
	is("openai", "two")
	if _, err := Load(); !errors.Is(err, ErrNone) {
		t.Errorf("with their keys this computer is linked: %v", err)
	}
	for range 2 { // that there is none any more is as good
		if err := Drop("sarvam"); err != nil {
			t.Error(err)
		}
	}
	is("sarvam", "")
	is("openai", "two")

	keyring.MockInitWithError(errors.New("the keychain is locked"))
	defer keyring.MockInit()
	_, err := Of("openai")
	for what, err := range map[string]error{"read": err, "keep": Give("openai", "k"), "take away": Drop("openai")} {
		if err == nil || !strings.Contains(err.Error(), "the keychain is locked") {
			t.Errorf("%s: %v", what, err)
		}
	}
}

// Whatever prints a key, or what holds one, does not tell it. They know it again by its last
// letters, unless these would be half of it.
func TestAKeyIsNotPrinted(t *testing.T) {
	t.Parallel()
	const key = Secret("sk-do-not-tell-anyone-3f2a")
	with := struct {
		Of  string
		Key Secret
	}{"sarvam", key}
	var logged strings.Builder
	slog.New(slog.NewJSONHandler(&logged, nil)).Info("given", "key", key)
	for _, v := range []string{fmt.Sprint(key), fmt.Sprintf("%v %+v %#v %s %q", key, key, key, key, key), fmt.Sprintf("%v %+v %#v", with, &with, with), logged.String()} {
		if strings.Contains(v, "tell") || !strings.Contains(v, "a key") {
			t.Errorf("printed it is %s", v)
		}
	}
	var got struct{ Key Secret }
	if err := json.Unmarshal([]byte(`{"key":"sk-do-not-tell-anyone-3f2a"}`), &got); err != nil || got.Key != key {
		t.Errorf("read it is %q (%v)", string(got.Key), err)
	}
	for k, want := range map[Secret]string{key: "3f2a", "a key of 16 abcd": "abcd", "15 letters long": "", "": ""} {
		if got := k.Last(); got != want {
			t.Errorf("the last of %d letters are %q, want %q", len(k), got, want)
		}
	}
}

package keys

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
)

//nolint:paralleltest // the store is the process's
func TestALinkIsKeptAndForgotten(t *testing.T) {
	keyring.MockInit()
	if _, err := Load(); !errors.Is(err, ErrNone) {
		t.Errorf("before there is one: %v", err)
	}
	if err := Forget(); err != nil {
		t.Errorf("forgetting none: %v", err)
	}
	want := Link{Server: "https://openarity.acme.dev", Team: "Acme", Device: "Dana’s Mac", Key: "oad_secret"}
	if err := Save(want); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(); err != nil || got != want {
		t.Errorf("kept %+v (%v)", got, err)
	}
	var logged strings.Builder
	slog.New(slog.NewJSONHandler(&logged, nil)).Info("linked", "as", want)
	for _, v := range []string{fmt.Sprint(want), fmt.Sprintf("%+v %#v %s", want, want, want), logged.String()} {
		if strings.Contains(v, "oad_secret") || !strings.Contains(v, "Dana’s Mac") {
			t.Errorf("a log would say %s", v)
		}
	}
	if err := Forget(); err != nil {
		t.Error(err)
	}
	if _, err := Load(); !errors.Is(err, ErrNone) {
		t.Errorf("once forgotten: %v", err)
	}
	for _, odd := range []string{"", "hello", `{"server":"https://a.example"}`, `{"key":"oad_x"}`} {
		if err := keyring.Set(service, account, odd); err != nil {
			t.Fatal(err)
		}
		if l, err := Load(); !errors.Is(err, ErrNone) {
			t.Errorf("%q is a link: %+v (%v)", odd, l, err)
		}
	}
}

//nolint:paralleltest // the store is the process's
func TestAStoreThatFailsIsSaid(t *testing.T) {
	keyring.MockInitWithError(errors.New("the keychain is locked"))
	defer keyring.MockInit()
	_, err := Load()
	for what, err := range map[string]error{"load": err, "save": Save(Link{Key: "k"}), "forget": Forget()} {
		if err == nil || errors.Is(err, ErrNone) || !strings.Contains(err.Error(), "the keychain is locked") {
			t.Errorf("%s: %v", what, err)
		}
	}
}

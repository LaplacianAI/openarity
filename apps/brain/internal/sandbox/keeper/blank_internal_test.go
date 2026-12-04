package keeper

import (
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox"
	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox/sandboxtest"
)

func TestBlankRemovesEverySecretTheRoomWasGiven(t *testing.T) {
	t.Parallel()
	w := Want{
		Env:     map[string]string{"HOST": "imap.example"},
		Secrets: map[string]string{"COOKIE": "li_at=abc123", "SHORT": "abc", "EMPTY": ""},
	}
	out := "host imap.example\ncookie li_at=abc123\ntoken tok-9f\nshort abc"
	got := blank(out, w, "tok-9f")
	want := "host imap.example\ncookie [secret]\ntoken [secret]\nshort [secret]"
	if got != want {
		t.Fatalf("blank = %q, want %q", got, want)
	}
}

// A secret is blanked in the forms a program prints one in too.
func TestBlankRemovesASecretsEncodedForms(t *testing.T) {
	t.Parallel()
	secret := `p@ss "word"/x+y`
	w := Want{Secrets: map[string]string{"PASS": secret}}
	for name, printed := range map[string]string{
		"JSON":       `{"pass":"p@ss \"word\"/x+y"}`,
		"query":      "pass=" + url.QueryEscape(secret),
		"path":       "/" + url.PathEscape(secret),
		"base64":     base64.StdEncoding.EncodeToString([]byte(secret)),
		"base64 url": base64.RawURLEncoding.EncodeToString([]byte(secret)),
	} {
		if got := blank(printed, w, ""); !strings.Contains(got, "[secret]") || strings.Contains(got, "word") && name != "base64" && name != "base64 url" {
			t.Errorf("%s: blank(%q) = %q", name, printed, got)
		}
		if got := blank(printed, w, ""); got == printed {
			t.Errorf("%s: %q was not blanked", name, printed)
		}
	}
}

// Each line of a secret with several is blanked, as a program may print one.
func TestBlankRemovesEachLineOfAMultiLineSecret(t *testing.T) {
	t.Parallel()
	key := "-----BEGIN KEY-----\nMIIBOgIBAAJBAKj34GkxFhD\n-----END KEY-----"
	w := Want{Secrets: map[string]string{"KEY": key}}
	got := blank("loading key: MIIBOgIBAAJBAKj34GkxFhD failed", w, "")
	if got != "loading key: [secret] failed" {
		t.Fatalf("blank = %q", got)
	}
}

// One pass: a [secret] written is not matched again, and a short secret's
// encodings are not blanked from ordinary text.
func TestBlankIsOnePassAndLeavesShortSecretsEncodingsAlone(t *testing.T) {
	t.Parallel()
	w := Want{Secrets: map[string]string{"A": "secret", "B": "cre", "C": "1"}}
	if got := blank("secret and cre", w, ""); got != "[secret] and [secret]" {
		t.Errorf("blank = %q, want each blanked once", got)
	}
	if got := blank("MQTT broker", w, ""); got != "MQTT broker" {
		t.Errorf("blank = %q: the base64 of a one-byte secret was blanked from ordinary text", got)
	}
}

// What the team is told: no control characters but line breaks and tabs,
// and blanked before it is cut, so a secret across the cut is gone whole.
func TestToldIsCleanAndBlankedBeforeItIsCut(t *testing.T) {
	t.Parallel()
	secret := "SECRETVALUE-0123456789"
	w := Want{Secrets: map[string]string{"S": secret}}
	if got := told("a\x00b\x1b[31mred\tok\nline", w, ""); got != "ab[31mred\tok\nline" {
		t.Errorf("told = %q, want control characters gone", got)
	}
	// The secret starts before the last toldBytes and ends inside them.
	out := strings.Repeat("x", 100) + "\n" + secret + strings.Repeat("y", toldBytes-10) + "\nthe reason"
	got := told(out, w, "")
	if strings.Contains(got, "0123456789") || strings.Contains(got, "SECRET") {
		t.Fatalf("a secret across the cut left a part: %q", got[:40])
	}
	// The cut landed in the long line, which goes; the last line stays.
	if got != "the reason" {
		t.Fatalf("told = %q, want the last whole line", got[max(0, len(got)-40):])
	}
}

// Output of one line longer than the cut keeps its end, blanked: there is
// no whole line to keep, and the end is where the reason is.
func TestToldKeepsTheEndOfASingleLongLine(t *testing.T) {
	t.Parallel()
	secret := "SECRETVALUE-0123456789"
	w := Want{Secrets: map[string]string{"S": secret}}
	out := `{"error":"` + strings.Repeat("x", toldBytes) + secret + `","reason":"no such package"}`
	got := told(out, w, "")
	if len(got) != toldBytes || !strings.HasSuffix(got, `[secret]","reason":"no such package"}`) {
		t.Fatalf("told is %d bytes ending %q, want the last %d, blanked", len(got), got[max(0, len(got)-50):], toldBytes)
	}
}

// A provider that cannot be asked is waited on; an exit is told blanked.
func TestExitedWaitsOnAFailedAskAndTellsAnExitBlanked(t *testing.T) {
	t.Parallel()
	k := &Keeper{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	rooms := sandboxtest.New(t, "TOKEN")
	id, err := rooms.Create(t.Context(), sandbox.Spec{})
	if err != nil {
		t.Fatal(err)
	}
	rooms.ExitedErr = errors.New("sandboxd busy")
	if e := k.exited(t.Context(), rooms, id, Want{}, "tok-9f"); e != nil {
		t.Fatalf("exited = %v, want nil when the provider cannot be asked", e)
	}
	rooms.ExitedErr = nil
	rooms.Exit = &sandbox.Exit{Code: 1, Output: "token tok-9f\x00 rejected"}
	if err := rooms.Start(t.Context(), id, []string{"x"}); err != nil {
		t.Fatal(err)
	}
	e := k.exited(t.Context(), rooms, id, Want{}, "tok-9f")
	if e == nil || e.Code != 1 || e.Output != "token [secret] rejected" {
		t.Fatalf("exited = %+v, want the exit with its token blanked", e)
	}
}

// A secret of several lines across the cut is blanked whole before the cut:
// cut first, its short last line would be left with nothing to match it.
func TestToldBlanksASecretOfSeveralLinesBeforeTheCut(t *testing.T) {
	t.Parallel()
	secret := "BEGIN" + strings.Repeat("k", toldBytes) + "\nqrs"
	w := Want{Secrets: map[string]string{"KEY": secret}}
	got := told(secret+"\nthe reason", w, "")
	if strings.Contains(got, "qrs") || got != "[secret]\nthe reason" {
		t.Fatalf("told = %q, want the whole secret blanked", got[max(0, len(got)-40):])
	}
}

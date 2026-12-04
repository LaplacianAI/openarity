package keeper

import "testing"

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

package teamsettings

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/secrets"
)

const wakeURL = "https://api.instabox.sh/v1/machines/m_abc/wake"

func sandboxdWith(wake string) string {
	return `{"provider":"sandboxd","url":"https://sbx.example","api_key":"tok","wake":` + wake + `}`
}

// The wake key goes to a path of its own under the sandbox kind, named by the
// id the row keeps, and never comes back out.
func TestAWakeKeyGoesToItsOwnPath(t *testing.T) {
	e := newEnv()
	rec := e.save(t, withSandbox(sandboxdWith(`{"url":"`+wakeURL+`","api_key":"ibk_secret"}`)))
	got := decode(t, rec)

	saved := e.store.upserts[0]
	if saved.SandboxWakeUrl == nil || *saved.SandboxWakeUrl != wakeURL || saved.SandboxWakeSecretID == nil {
		t.Fatalf("saved %v, %v", saved.SandboxWakeUrl, saved.SandboxWakeSecretID)
	}
	if len(e.secrets.puts) != 2 {
		t.Fatalf("puts %+v, want the token and the wake key", e.secrets.puts)
	}
	p := e.secrets.puts[1]
	if want := secrets.Path(e.team, secrets.KindSandbox, *saved.SandboxWakeSecretID); p.path != want || p.value != "ibk_secret" {
		t.Errorf("put %+v, want %s", p, want)
	}
	if got.Sandbox.Wake == nil || got.Sandbox.Wake.URL != wakeURL || !got.Sandbox.Wake.KeySet {
		t.Errorf("wake = %+v", got.Sandbox.Wake)
	}
	if strings.Contains(rec.Body.String(), "ibk_secret") {
		t.Errorf("the response carries the key: %s", rec.Body)
	}
}

func TestAWakeIsKeptWhenASaveLeavesItOut(t *testing.T) {
	e := newEnv()
	id, wid := uuid.New(), uuid.New()
	e.storedSandbox("sandboxd", &id, ptr("https://sbx.example"))
	e.store.row.SandboxWakeUrl, e.store.row.SandboxWakeSecretID = ptr(wakeURL), &wid

	for name, body := range map[string]string{
		"no sandbox":        withSandbox(""),
		"a sandbox no wake": withSandbox(`{"provider":"sandboxd","url":"https://sbx.example"}`),
		"the same url":      withSandbox(sandboxdWith(`{"url":"` + wakeURL + `"}`)),
	} {
		e.store.upserts = nil
		if rec := e.save(t, body); rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d: %s", name, rec.Code, rec.Body)
		}
		if p := e.store.upserts[0]; p.SandboxWakeSecretID == nil || *p.SandboxWakeSecretID != wid {
			t.Errorf("%s: the stored wake was not kept", name)
		}
	}
}

func TestAWakeIsClearedByNullAndByAnotherProvider(t *testing.T) {
	for name, sb := range map[string]string{
		"null":             `{"provider":"sandboxd","url":"https://sbx.example","wake":null}`,
		"another provider": `{"provider":"daytona","url":"https://sbx.example","api_key":"k"}`,
		"none":             `{"provider":"none"}`,
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv()
			id, wid := uuid.New(), uuid.New()
			e.storedSandbox("sandboxd", &id, ptr("https://sbx.example"))
			e.store.row.SandboxWakeUrl, e.store.row.SandboxWakeSecretID = ptr(wakeURL), &wid
			if rec := e.save(t, withSandbox(sb)); rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body)
			}
			if p := e.store.upserts[0]; p.SandboxWakeUrl != nil || p.SandboxWakeSecretID != nil {
				t.Errorf("saved %v, %v", p.SandboxWakeUrl, p.SandboxWakeSecretID)
			}
		})
	}
}

func TestABadWakeIsRefused(t *testing.T) {
	id, wid := uuid.New(), uuid.New()
	for name, tc := range map[string]struct{ sandbox, says string }{
		"plain http":          {sandboxdWith(`{"url":"http://api.instabox.sh/w","api_key":"k"}`), "sandbox.wake.url must be a URL"},
		"an address":          {sandboxdWith(`{"url":"https://10.0.0.5/w","api_key":"k"}`), "private"},
		"a public address":    {sandboxdWith(`{"url":"https://8.8.8.8/w","api_key":"k"}`), "private"},
		"credentials":         {sandboxdWith(`{"url":"https://u:p@api.instabox.sh/w","api_key":"k"}`), "must not carry credentials"},
		"a query":             {sandboxdWith(`{"url":"https://api.instabox.sh/w?k=1","api_key":"k"}`), "query"},
		"no key":              {sandboxdWith(`{"url":"` + wakeURL + `"}`), "sandbox.wake.api_key is required"},
		"an empty key":        {sandboxdWith(`{"url":"` + wakeURL + `","api_key":""}`), "must not be empty"},
		"daytona with a wake": {`{"provider":"daytona","api_key":"k","wake":{"url":"` + wakeURL + `","api_key":"k"}}`, "sandbox.wake is for sandboxd"},
		"none with a wake":    {`{"provider":"none","wake":{"url":"` + wakeURL + `","api_key":"k"}}`, "none takes none"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv()
			e.storedSandbox("sandboxd", &id, ptr("https://sbx.example"))
			e.store.row.SandboxWakeUrl, e.store.row.SandboxWakeSecretID = ptr("https://other.example/w"), &wid
			rec := e.save(t, withSandbox(tc.sandbox))
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), tc.says) {
				t.Errorf("status %d %q, want 400 saying %q", rec.Code, rec.Body, tc.says)
			}
			if len(e.secrets.puts) != 0 || len(e.store.upserts) != 0 {
				t.Error("a refused wake wrote something")
			}
		})
	}
}

// A save that fails after the wake key was written leaves it named, so the
// reaper deletes it.
func TestAFailedSaveForgetsTheWakeKeyItWrote(t *testing.T) {
	e := newEnv()
	e.store.upsertErr = errAny
	e.save(t, withSandbox(sandboxdWith(`{"url":"`+wakeURL+`","api_key":"ibk_secret"}`)))

	if len(e.store.recorded) != 2 {
		t.Fatalf("recorded %+v, want the token and the wake key", e.store.recorded)
	}
	for i, r := range e.store.recorded {
		if r.Path != e.secrets.puts[i].path || r.TeamID != e.team {
			t.Errorf("recorded %+v, want the path written", r)
		}
	}
}

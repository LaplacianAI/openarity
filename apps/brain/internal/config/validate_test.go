package config

import (
	"reflect"
	"strings"
	"testing"
)

// The defaults must be valid. If they are not, nobody can start the process
// without overriding something first.
func TestValidateAcceptsDefaults(t *testing.T) {
	t.Parallel()

	cfg, err := load(noEnv())
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config must be valid, got: %v", err)
	}
}

// FalkorDB and Redis are separate servers; one URL means one port for both.
func TestFalkorAndRedisMustDiffer(t *testing.T) {
	t.Parallel()

	cfg, err := load(map[string]string{
		"OPENARITY_FALKOR_DB_URL": "redis://127.0.0.1:6379",
		"OPENARITY_REDIS_URL":     "redis://127.0.0.1:6379",
	})
	if err != nil {
		return // rejected at load, fine
	}
	if err := cfg.Validate(); err == nil {
		t.Error("identical FalkorDBURL and RedisURL accepted")
	}
}

// Every URL field must reject a value with the wrong scheme.
func TestValidateRejectsWrongSchemePerField(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"OPENARITY_POSTGRES_DSN":     "redis://127.0.0.1:6379",
		"OPENARITY_REDIS_URL":        "http://127.0.0.1:6379",
		"OPENARITY_FALKOR_DB_URL":    "postgres://127.0.0.1:6380",
		"OPENARITY_SECRETS_ADDR":     "redis://127.0.0.1:8200",
		"OPENARITY_LLM_BASE_URL":     "redis://127.0.0.1:20128",
		"OPENARITY_MCP_REGISTRY_URL": "ftp://registry.example",
	}
	for key, bad := range tests {
		if cfg, err := load(map[string]string{key: bad}); err == nil {
			t.Errorf("%s=%q accepted, got %+v", key, bad, cfg)
		}
	}
}

func TestValidateRejectsBadBinds(t *testing.T) {
	t.Parallel()

	for _, key := range []string{"OPENARITY_API_BIND", "OPENARITY_WEBHOOK_BIND", "OPENARITY_BROWSER_PROXY_BIND"} {
		for _, bad := range []string{"localhost", "127.0.0.1:abc", "127.0.0.1:99999"} {
			if _, err := load(map[string]string{key: bad}); err == nil {
				t.Errorf("%s=%q accepted", key, bad)
			}
		}
	}
}

func TestValidateRejectsAWebhookPublicURLItCannotHandOut(t *testing.T) {
	t.Parallel()

	tests := map[string]struct{ url, env, said string }{
		"a user and password": {"https://user:pw@hooks.example.com", "development", "user or password"},
		"a user alone":        {"https://user@hooks.example.com", "development", "user or password"},
		"a query":             {"https://hooks.example.com?x=1", "development", "query or a fragment"},
		"a bare question":     {"https://hooks.example.com?", "development", "query or a fragment"},
		"a fragment":          {"https://hooks.example.com#x", "development", "query or a fragment"},
		"http in staging":     {"http://hooks.example.com", "staging", "must be https"},
		"http in production":  {"http://hooks.example.com", "production", "must be https"},
		"no host":             {"https://", "development", "must have a host"},
		"another scheme":      {"ftp://hooks.example.com", "development", "schemes"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := checkWebhookPublicURL(tc.url, Environment(tc.env))
			if err == nil || !strings.Contains(err.Error(), tc.said) {
				t.Errorf("checkWebhookPublicURL(%q, %s) = %v, want an error saying %q", tc.url, tc.env, err, tc.said)
			}
		})
	}
}

func TestValidateAcceptsAWebhookPublicURLItCanHandOut(t *testing.T) {
	t.Parallel()

	tests := map[string]struct{ url, env string }{
		"unset":               {"", "production"},
		"https":               {"https://hooks.example.com", "production"},
		"behind a path":       {"https://example.com/openarity/", "staging"},
		"http in development": {"http://127.0.0.1:21121", "development"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if err := checkWebhookPublicURL(tc.url, Environment(tc.env)); err != nil {
				t.Errorf("checkWebhookPublicURL(%q, %s) = %v", tc.url, tc.env, err)
			}
		})
	}
}

// Wired into Validate, not only written: a check nobody calls passes its own
// tests.
func TestValidateChecksTheWebhookPublicURL(t *testing.T) {
	t.Parallel()

	if _, err := load(map[string]string{"OPENARITY_WEBHOOK_PUBLIC_URL": "https://u:p@hooks.example.com"}); err == nil {
		t.Error("load accepted a WEBHOOK_PUBLIC_URL with a password in it")
	}
}

// PUBLIC_URL is where an authorization server sends a browser back, so it is
// held to what OAuth accepts for a redirect, and it is an origin alone.
func TestValidateRefusesAPublicURLNoSignInCouldReturnTo(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ url, said string }{
		{"http://openarity.example.com", "https"},
		{"http://10.0.0.5:21120", "https"},
		{"https://u:p@openarity.example.com", "user or password"},
		{"https://openarity.example.com/ui", "origin"},
		{"https://openarity.example.com/?x=1", "origin"},
		{"https://openarity.example.com/#top", "origin"},
		{"ftp://openarity.example.com", "PUBLIC_URL"},
		{"https://openarity.example.com.", "dot"},
		{"https://öpenarity.example.com", "punycode"},
		{"https://openarity.example.com//", "origin"},
		{"https://:443", "no host name"},
	} {
		err := checkPublicURL(tc.url)
		if err == nil || !strings.Contains(err.Error(), tc.said) {
			t.Errorf("checkPublicURL(%q) = %v, want an error saying %q", tc.url, err, tc.said)
		}
	}
}

func TestValidateAcceptsAPublicURLASignInCanReturnTo(t *testing.T) {
	t.Parallel()

	// http://LOCALHOST is localhost: ParseOrigin lowercases the host (as a
	// browser does) before loopback compares it.
	for _, u := range []string{
		"", "https://openarity.example.com", "https://openarity.example.com/", "https://openarity.example.com:8443",
		"http://localhost:21120", "http://LOCALHOST:21120", "http://127.0.0.1:21120", "http://[::1]:21120",
	} {
		if err := checkPublicURL(u); err != nil {
			t.Errorf("checkPublicURL(%q) = %v", u, err)
		}
	}
}

// APPS_ORIGIN is an origin, held to what PUBLIC_URL is, on a host name of
// its own, and only beside a PUBLIC_URL.
func TestValidateRefusesAnAppsOriginTheDashboardCannotFrame(t *testing.T) {
	t.Parallel()

	const public = "https://openarity.example.com"
	for _, tc := range []struct{ apps, public, said string }{
		{"http://apps.example.com", public, "https"},
		{"https://u:p@apps.example.com", public, "user or password"},
		{"https://apps.example.com/proxy", public, "origin"},
		{"https://apps.example.com/?x=1", public, "origin"},
		{"ftp://apps.example.com", public, "APPS_ORIGIN"},
		{"https://apps.example.com", "", "PUBLIC_URL"},
		{"https://openarity.example.com:8443", public, "host name of its own"},
		{"https://OPENARITY.example.com", public, "host name of its own"},
		{"http://localhost:21122", "http://localhost:21120", "host name of its own"},
		{"https://apps.example.com.", public, "dot"},
		{"https://apps.example.com//", public, "origin"},
		{"https://äpps.example.com", public, "punycode"},
		{"http://[::1]:21120", "http://localhost:21120", "IPv6"},
		{"https://:443", public, "no host name"},
	} {
		_, err := checkAppsOrigin(tc.apps, tc.public)
		if err == nil || !strings.Contains(err.Error(), tc.said) {
			t.Errorf("checkAppsOrigin(%q, %q) = %v, want an error saying %q", tc.apps, tc.public, err, tc.said)
		}
	}
}

// The clash is told by the settings' names; the host is not repeated.
func TestAnAppsOriginOnTheDashboardsHostIsNotRepeated(t *testing.T) {
	t.Parallel()

	_, err := checkAppsOrigin("https://dashboard.example.org:8443", "https://dashboard.example.org")
	if err == nil || !strings.Contains(err.Error(), "PUBLIC_URL's") || strings.Contains(err.Error(), "example.org") {
		t.Errorf("checkAppsOrigin = %v, want the clash told without the host", err)
	}
}

func TestValidateAcceptsAnAppsOriginTheDashboardCanFrame(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ apps, public string }{
		{"", ""},
		{"", "https://openarity.example.com"},
		{"https://apps.openarity.example.com", "https://openarity.example.com"},
		{"https://apps.openarity.example.com/", "https://openarity.example.com"},
		{"http://127.0.0.1:21120", "http://localhost:21120"},
		{"http://LOCALHOST:21122", "http://127.0.0.1:21120"},
	} {
		if _, err := checkAppsOrigin(tc.apps, tc.public); err != nil {
			t.Errorf("checkAppsOrigin(%q, %q) = %v", tc.apps, tc.public, err)
		}
	}
}

// An origin reads as a browser writes it, so a page's origin compares equal.
func TestAnOriginIsCanonicalAsABrowserWritesIt(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{
		"https://Openarity.Example.com:443":  "https://openarity.example.com",
		"HTTPS://openarity.example.com/":     "https://openarity.example.com",
		"http://localhost:80":                "http://localhost",
		"http://127.0.0.1:21120":             "http://127.0.0.1:21120",
		"https://openarity.example.com:8443": "https://openarity.example.com:8443",
		"http://[::1]:21120":                 "http://[::1]:21120",
		"http://[::1]":                       "http://[::1]",
	} {
		if got, err := ParseOrigin("FIELD", in); err != nil || got.String() != want {
			t.Errorf("ParseOrigin(%q) = %v, %v; want %q", in, got, err, want)
		}
	}
	// Anything but an origin a browser names as written is an error, never
	// dropped, in the field's name. It names what is wrong, never the value
	// or a part of it: it is logged.
	for _, bad := range []string{
		"", "apps.example.org", "https://%zz", "https://:443", "https://u:secret@%zz", "https://u:secret@apps.example.org",
		"ftp://apps.example.org", "https://apps.example.org/secret", "https://apps.example.org/?secret", "https://apps.example.org/#secret",
		"https://apps.example.org.", "https://äpps.example.org",
	} {
		got, err := ParseOrigin("FIELD", bad)
		switch {
		case err == nil:
			t.Errorf("ParseOrigin(%q) = %v, want an error", bad, got)
		case !strings.HasPrefix(err.Error(), "FIELD"):
			t.Errorf("ParseOrigin(%q) = %v, which does not name the field", bad, err)
		case (bad != "" && strings.Contains(err.Error(), bad)) || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "example.org"):
			t.Errorf("ParseOrigin(%q) = %v, which repeats the value", bad, err)
		}
	}
}

func TestValidateChecksTheAppsOrigin(t *testing.T) {
	t.Parallel()

	if _, err := load(map[string]string{"OPENARITY_APPS_ORIGIN": "https://apps.example.com"}); err == nil {
		t.Error("an APPS_ORIGIN with no PUBLIC_URL was accepted")
	}
	cfg, err := load(map[string]string{
		"OPENARITY_APPS_ORIGIN": "https://Apps.Example.com:443/", "OPENARITY_PUBLIC_URL": "https://openarity.example.com",
	})
	if err != nil || cfg.AppsOrigin != "https://apps.example.com" {
		t.Errorf("load = %q, %v; want the apps origin as a browser names it", cfg.AppsOrigin, err)
	}
}

func TestValidateChecksThePublicURL(t *testing.T) {
	t.Parallel()

	if _, err := load(map[string]string{"OPENARITY_PUBLIC_URL": "http://openarity.example.com"}); err == nil {
		t.Error("load accepted a PUBLIC_URL no authorization server would send a browser back to")
	}
}

func TestStringRedactsThePublicURL(t *testing.T) {
	t.Parallel()

	cfg := Config{PublicURL: "https://user:pass@openarity.example.com"}
	if strings.Contains(cfg.String(), "pass") {
		t.Errorf("String() = %s, carries the password", cfg.String())
	}
}

func TestCheckHostPort(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in      string
		wantErr bool
	}{
		{"127.0.0.1:21120", false},
		{"0.0.0.0:8080", false},
		{"[::1]:8080", false},
		{"localhost", true},       // no port
		{"127.0.0.1:", true},      // empty port
		{"127.0.0.1:abc", true},   // not a number
		{"127.0.0.1:99999", true}, // out of range
		{"127.0.0.1:0", true},     // 0 means "any free port"
		{"", true},
	}
	for _, tt := range tests {
		err := checkHostPort("FIELD", tt.in)
		if (err != nil) != tt.wantErr {
			t.Errorf("checkHostPort(%q) err=%v, wantErr=%v", tt.in, err, tt.wantErr)
		}
	}
}

func TestCheckURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in      string
		schemes []string
		wantErr bool
	}{
		{"http://127.0.0.1:20128/v1", httpSchemes, false},
		{"https://example.com", httpSchemes, false},
		{"redis://127.0.0.1:6380", redisSchemes, false},
		{"rediss://127.0.0.1:6380", redisSchemes, false},
		{"postgres://u:p@localhost:5432/db", postgresSchemes, false},
		{"postgresql://u:p@localhost:5432/db", postgresSchemes, false},
		{"nonsense", httpSchemes, true}, // no scheme, no host
		{"http://", httpSchemes, true},  // no host
		{"", httpSchemes, true},         // empty
		// url.Parse itself errors on these two — the rare case it does.
		{"://foo", httpSchemes, true},          // missing protocol scheme
		{"127.0.0.1:6380", redisSchemes, true}, // bare host:port, not a URL
		{"http://ex ample.com", httpSchemes, true},
		{"redis://127.0.0.1:6380", httpSchemes, true}, // wrong scheme
		{"postgres://localhost:5432/x", redisSchemes, true},
		{"HTTP://example.com", httpSchemes, false}, // url.Parse lowercases the scheme
	}
	for _, tt := range tests {
		err := checkURL("FIELD", tt.in, tt.schemes...)
		if (err != nil) != tt.wantErr {
			t.Errorf("checkURL(%q, %v) err=%v, wantErr=%v", tt.in, tt.schemes, err, tt.wantErr)
		}
	}
}

// Error messages must name the field, so an operator knows what to fix.
func TestErrorsNameTheField(t *testing.T) {
	t.Parallel()

	err := checkHostPort("API_BIND", "broken")
	if err == nil || !strings.Contains(err.Error(), "API_BIND") {
		t.Errorf("error should name API_BIND, got: %v", err)
	}

	err = checkURL("SECRETS_ADDR", "nonsense", httpSchemes...)
	if err == nil || !strings.Contains(err.Error(), "SECRETS_ADDR") {
		t.Errorf("error should name SECRETS_ADDR, got: %v", err)
	}
}

// url.Parse quotes the whole URL in its error, and the parts it names are
// often the password itself: one holding a / ends the host early, so the
// parser reports the start of the password as a bad port. An error reaches
// stderr and the log shipper, so a URL that will not parse is refused
// without the parser's words.
func TestAURLThatWillNotParseIsNotRepeated(t *testing.T) {
	t.Parallel()

	for _, field := range []string{
		"POSTGRES_DSN", "REDIS_URL", "FALKOR_DB_URL", "SECRETS_ADDR",
		"LLM_BASE_URL", "EMBEDDING_BASE_URL", "OIDC_ISSUER",
	} {
		for name, raw := range map[string]string{
			"a bad port":                 "http://user:urlsecret@host:abc/v1",
			"a slash in the password":    "http://user:url/secret@host/v1",
			"a bad escape":               "http://user:urlsecret%zz@host/v1",
			"a trailing newline":         "http://user:urlsecret@host/v1\n",
			"a control character inside": "http://user:url\x7fsecret@host/v1",
		} {
			_, err := load(map[string]string{
				"OPENARITY_" + field:             raw,
				"OPENARITY_OIDC_ENABLED":         "true",
				"OPENARITY_EMBEDDING_MODEL":      "m",
				"OPENARITY_EMBEDDING_DIMENSIONS": "3",
			})
			if err == nil || !strings.Contains(err.Error(), field+" cannot be parsed as a URL") {
				t.Errorf("%s, %s: err = %v, want the setting named as unparseable", field, name, err)
				continue
			}
			for _, part := range []string{"secret", "user", "%zz", ":url", "host"} {
				if strings.Contains(err.Error(), part) {
					t.Errorf("%s, %s: the refusal repeats %q from the value: %v", field, name, part, err)
				}
			}
		}
	}
}

// The checks that pass the parser name what is missing and never the value.
func TestAURLRefusedForItsShapeIsNotRepeated(t *testing.T) {
	t.Parallel()

	for name, raw := range map[string]string{
		"no scheme":    "user:urlsecret@gateway.example.com/v1",
		"no host":      "http://user:urlsecret@/v1",
		"wrong scheme": "redis://user:urlsecret@gateway.example.com",
	} {
		_, err := load(map[string]string{"OPENARITY_LLM_BASE_URL": raw})
		if err == nil || !strings.Contains(err.Error(), "LLM_BASE_URL") {
			t.Errorf("%s: err = %v, want a refusal naming the setting", name, err)
			continue
		}
		if strings.Contains(err.Error(), "urlsecret") {
			t.Errorf("%s: the refusal repeats the password: %v", name, err)
		}
	}
}

// none turns the builder's look-up off; it is not a URL, and not refused as one.
func TestTheMCPRegistryCanBeTurnedOff(t *testing.T) {
	t.Parallel()

	cfg, err := load(map[string]string{"OPENARITY_MCP_REGISTRY_URL": NoMCPRegistry})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.MCPRegistryURL != NoMCPRegistry {
		t.Errorf("MCPRegistryURL = %q, want %q", cfg.MCPRegistryURL, NoMCPRegistry)
	}
}

// The origin settings' names, which their errors give, are the names they
// are read by.
func TestTheOriginSettingsAreNamedAsTheyAreRead(t *testing.T) {
	t.Parallel()

	typ := reflect.TypeFor[Config]()
	for field, name := range map[string]string{"PublicURL": PublicURLSetting, "AppsOrigin": AppsOriginSetting} {
		f, ok := typ.FieldByName(field)
		if !ok || f.Tag.Get("env") != name {
			t.Errorf("Config.%s is read as %q, and its errors name %q", field, f.Tag.Get("env"), name)
		}
	}
}

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	apispec "github.com/LaplacianAI/openarity/apps/brain/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/config"
	"github.com/LaplacianAI/openarity/apps/brain/internal/server"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// The spec is a hand-written contract, so nothing stops it drifting from the
// service except a test. These are that test: every route described, every
// description served.

// probeRoutes are mounted by internal/server rather than by a Router, because
// they must answer whether or not authentication is configured. They are in
// the spec all the same — a client cares that they exist, not which mux
// registered them.
var probeRoutes = []string{"GET /healthz", "GET /readyz"}

// devOnlyRoutes serve the documentation. They are deliberately absent from the
// spec: they exist only in development, and a description of itself is not
// part of the API's contract.
var devOnlyRoutes = []string{"GET /docs", "GET /openapi.yaml"}

// publicRoutes answer without a token in every environment. The list is
// deliberately hand-written and short: a route joins it by being named here,
// never by a flag someone set on a router. An MCP sign-in's callback is one:
// the browser arrives from the authorization server with no token, and the
// state it carries is the only proof, taken once. A device's claim is
// another: the pass and the secret behind it are its proof, taken once.
var publicRoutes = []string{"GET /auth/config", "GET /oauth/mcp/callback", "POST /device/claim"}

// deviceRoutes take a linked device's key, which the package checks itself
// (internal/api/device), and no person's token. The spec says so of each, and
// TestEveryDeviceRouteAsksForADevicesKey asks them.
var deviceRoutes = []string{
	"GET /device", "DELETE /device", "POST /device/say", "POST /device/approvals/{approvalID}",
	"POST /device/looks/{look}", "POST /device/stop", "GET /device/events",
	"GET /device/schedules",
	"POST /device/schedules/{schedule}/due", "PUT /device/schedules/{schedule}/paused",
	"GET /device/watchers", "POST /device/watchers/{watcher}/found", "PUT /device/watchers/{watcher}/paused",
}

// uiRoutes serve the dashboard: HTML and its assets, not API operations.
//
// Absent from the spec for the same reason devOnlyRoutes are — a page is not
// part of the API's contract, and describing one would put it in the generated
// CLI client, which has no use for HTML. Unlike those, these ship in every
// environment: a deployment serving the API without the dashboard would be a
// build nobody asked for.
//
// Public because a browser fetches the page and its scripts before it has a
// token. Nothing behind them reads the database, so the pattern below is the
// entire surface — "GET /ui/" is a subtree match covering every asset.
var uiRoutes = []string{"GET /{$}", "GET /ui", "GET /ui/"}

// appsHost is the apps host withApps turns on.
const appsHost = "apps.example.com"

// appsRoutes is the apps host's, served with APPS_ORIGIN set (withApps),
// public because a browser frames it holding no token, and in no spec: it
// is a page on a host of its own, not an operation of the API.
var appsRoutes = []string{"GET " + appsHost + "/proxy", appsHost + "/"}

// withApps is cfg with apps on, so every check here sees the apps host too.
func withApps(cfg *config.Config) *config.Config {
	cfg.AppsOrigin = "https://" + appsHost
	cfg.PublicURL = "https://openarity.example.com"
	return cfg
}

// routersFor is newRouters with every dependency nil: these tests read the
// routing table, and serve nothing.
func routersFor(t *testing.T, cfg *config.Config) []server.Router {
	t.Helper()
	routers, err := bareRouters(cfg)
	if err != nil {
		t.Fatalf("newRouters: %v", err)
	}
	return routers
}

// bareRouters is newRouters with every dependency nil, and its error.
func bareRouters(cfg *config.Config) ([]server.Router, error) {
	return newRouters(cfg, discardLogger(), routerDeps{})
}

type patterned interface {
	Patterns() []string
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// servedRoutes is every "METHOD /path" the brain answers in the given
// environment. The store and authorizer are nil because nothing here serves a
// request — only the routing table is read.
func servedRoutes(t *testing.T, environment config.Environment) []string {
	t.Helper()

	cfg := withApps(&config.Config{Environment: environment})

	routes := slices.Clone(probeRoutes)
	for _, r := range routersFor(t, cfg) {
		p, ok := r.(patterned)
		if !ok {
			t.Fatalf("%T does not expose Patterns, so it cannot be checked against the spec", r)
		}
		for _, pattern := range p.Patterns() {
			routes = append(routes, asOpenAPI(pattern))
		}
	}

	sort.Strings(routes)
	return routes
}

// asOpenAPI spells a mux pattern the way the spec must. The mux writes a
// wildcard that takes the rest of the path as {path...}; OpenAPI has no such
// syntax and writes {path}. That is the one translation — anything else that
// differs is drift, and is reported.
func asOpenAPI(pattern string) string {
	return strings.ReplaceAll(pattern, "...}", "}")
}

// specRoutes is every operation described in api/openapi.yaml, in the same
// "METHOD /path" form the router produces.
func specRoutes(t *testing.T) []string {
	t.Helper()

	var doc struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(apispec.Spec, &doc); err != nil {
		t.Fatalf("the embedded spec is not valid YAML: %v", err)
	}
	if len(doc.Paths) == 0 {
		t.Fatal("the spec describes no paths, so this test would pass vacuously")
	}

	verbs := []string{"get", "post", "put", "patch", "delete"}

	var routes []string
	for path, operations := range doc.Paths {
		for verb := range operations {
			if slices.Contains(verbs, verb) {
				routes = append(routes, strings.ToUpper(verb)+" "+path)
			}
		}
	}

	sort.Strings(routes)
	return routes
}

// The contract, in both directions. An endpoint added without a description
// fails here rather than reaching a client undocumented; a description left
// behind by a deleted route fails here rather than sending someone after an
// endpoint that is gone.
func TestEveryRouteIsInTheSpec(t *testing.T) {
	t.Parallel()

	served := servedRoutes(t, config.EnvironmentProduction)
	described := specRoutes(t)

	for _, route := range served {
		if slices.Contains(uiRoutes, route) || slices.Contains(appsRoutes, route) {
			continue
		}
		if !slices.Contains(described, route) {
			t.Errorf("%s is served but not in api/openapi.yaml — see the update-api-spec skill", route)
		}
	}
	for _, route := range described {
		if !slices.Contains(served, route) {
			t.Errorf("%s is in api/openapi.yaml but nothing serves it", route)
		}
	}
}

// A guard on the guard: if newRouters ever returns nothing, the comparison
// above still passes when the spec is also empty.
func TestTheContractTestHasSomethingToCompare(t *testing.T) {
	t.Parallel()

	served := servedRoutes(t, config.EnvironmentProduction)
	if len(served) <= len(probeRoutes) {
		t.Fatalf("only the probes are served (%v) — newRouters returned nothing", served)
	}
	if len(specRoutes(t)) < len(served)-len(uiRoutes)-len(appsRoutes) {
		t.Error("the spec describes fewer operations than are served")
	}
}

// The documentation routes are development-only. Mounting them elsewhere
// publishes a map of every endpoint and its authorisation rules, without a
// token.
func TestDocsAreMountedOnlyInDevelopment(t *testing.T) {
	t.Parallel()

	production := servedRoutes(t, config.EnvironmentProduction)
	for _, route := range devOnlyRoutes {
		if slices.Contains(production, route) {
			t.Errorf("%s is served in production", route)
		}
	}

	development := servedRoutes(t, config.EnvironmentDevelopment)
	for _, route := range devOnlyRoutes {
		if !slices.Contains(development, route) {
			t.Errorf("%s is missing in development", route)
		}
	}
}

// Adding the docs must not change anything else. A router that quietly took
// over "/" would shadow the API and only show up in development.
func TestDocsAddNothingButTheirOwnRoutes(t *testing.T) {
	t.Parallel()

	production := servedRoutes(t, config.EnvironmentProduction)
	development := servedRoutes(t, config.EnvironmentDevelopment)

	if len(development) != len(production)+len(devOnlyRoutes) {
		t.Fatalf("development serves %v, production %v — the difference is not just the docs",
			development, production)
	}
	for _, route := range production {
		if !slices.Contains(development, route) {
			t.Errorf("%s is served in production but not in development", route)
		}
	}
}

// An unknown environment string is not development. A typo in a deployment's
// configuration must fail closed.
func TestOnlyDevelopmentGetsTheDocs(t *testing.T) {
	t.Parallel()

	for _, environment := range []config.Environment{"", "prod", "Development", "dev", config.EnvironmentStaging, config.EnvironmentTest} {
		routes := servedRoutes(t, environment)
		for _, route := range devOnlyRoutes {
			if slices.Contains(routes, route) {
				t.Errorf("environment %q served %s", environment, route)
			}
		}
	}
}

// Every data route stays behind authentication. Public is for documentation
// and for the one endpoint that says how to authenticate; a data route that
// acquires the flag is a silent authentication bypass.
func TestOnlyDeclaredRoutesArePublic(t *testing.T) {
	t.Parallel()

	cfg := withApps(&config.Config{Environment: config.EnvironmentDevelopment})
	allowed := slices.Concat(devOnlyRoutes, publicRoutes, deviceRoutes, uiRoutes, appsRoutes)

	for _, r := range routersFor(t, cfg) {
		if !r.Public() {
			continue
		}

		p, ok := r.(patterned)
		if !ok {
			t.Fatalf("%T is public and cannot be inspected", r)
		}
		for _, route := range p.Patterns() {
			if !slices.Contains(allowed, route) {
				t.Errorf("%s is served without authentication", route)
			}
		}
	}
}

// The device's routes stand outside the guard, so each must refuse on its own
// whoever brings no device's key: nobody at all, or a person signed in. Asked
// of the routers as they are mounted, with no store behind them: a route that
// looked further first would panic here. The spec says the same of each.
func TestEveryDeviceRouteAsksForADevicesKey(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	for _, r := range routersFor(t, &config.Config{Environment: config.EnvironmentProduction}) {
		if p, ok := r.(patterned); ok && slices.Contains(p.Patterns(), deviceRoutes[0]) {
			r.Register(mux, nil)
			for _, pattern := range p.Patterns() {
				if !slices.Contains(deviceRoutes, pattern) && !slices.Contains(publicRoutes, pattern) {
					t.Errorf("%s is served beside them and is in neither list", pattern)
				}
			}
		}
	}
	var doc struct {
		Paths map[string]map[string]yaml.Node `yaml:"paths"`
	}
	if err := yaml.Unmarshal(apispec.Spec, &doc); err != nil {
		t.Fatal(err)
	}
	for _, route := range deviceRoutes {
		method, path, _ := strings.Cut(route, " ")
		for _, bearer := range []string{"", "Bearer eyJhbGciOiJSUzI1NiJ9.e30.c2ln"} {
			req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(`{}`))
			if bearer != "" {
				req.Header.Set("Authorization", bearer)
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s with %q: %d, want 401", route, bearer, rec.Code)
			}
		}
		var op struct {
			Security []map[string][]string `yaml:"security"`
		}
		node := doc.Paths[path][strings.ToLower(method)]
		if err := node.Decode(&op); err != nil {
			t.Fatalf("%s in the spec: %v", route, err)
		}
		if len(op.Security) != 1 || op.Security[0]["deviceKey"] == nil {
			t.Errorf("the spec says %s takes %v, want a device's key", route, op.Security)
		}
	}
}

// The CLI's first call, before it holds anything. Mounting it in development
// only would mean a staging or production client had no way to discover the
// flow, which is the whole reason the endpoint exists.
func TestAuthConfigIsServedInEveryEnvironment(t *testing.T) {
	t.Parallel()

	for _, environment := range []config.Environment{
		config.EnvironmentDevelopment,
		config.EnvironmentStaging,
		config.EnvironmentProduction,
	} {
		routes := servedRoutes(t, environment)
		for _, route := range publicRoutes {
			if !slices.Contains(routes, route) {
				t.Errorf("environment %q does not serve %s", environment, route)
			}
		}
	}
}

// server.Router is guaranteed by the slice type; Patterns is not. A domain
// package returning something that satisfies only the first would make every
// check in this file skip it silently, so the assertion is here rather than
// inside a t.Fatalf nobody reaches.
func TestEveryRouterExposesItsPatterns(t *testing.T) {
	t.Parallel()

	cfg := withApps(&config.Config{Environment: config.EnvironmentDevelopment})
	routers := routersFor(t, cfg)

	if len(routers) == 0 {
		t.Fatal("newRouters returned nothing")
	}

	for _, r := range routers {
		if _, ok := r.(patterned); !ok {
			t.Errorf("%T does not expose Patterns", r)
		}
	}
}

// The translation touches only a trailing wildcard. Were it to rewrite more,
// two different routes could compare equal to one described path.
func TestOnlyARestOfPathWildcardIsTranslated(t *testing.T) {
	t.Parallel()

	for pattern, want := range map[string]string{
		"GET /teams/{id}/skills/{skillID}/files/{path...}": "GET /teams/{id}/skills/{skillID}/files/{path}",
		"GET /teams/{id}/skills/{skillID}":                 "GET /teams/{id}/skills/{skillID}",
		"GET /docs/":                                       "GET /docs/",
	} {
		if got := asOpenAPI(pattern); got != want {
			t.Errorf("asOpenAPI(%q) = %q, want %q", pattern, got, want)
		}
	}
}

// The session stream's events are sdk/stream's catalog, and the spec says what
// each frame holds. The two are written separately, so each kind's schema in
// the spec must name exactly the fields the catalog does, and require the same.
func TestTheSpecDescribesTheStreamCatalog(t *testing.T) {
	type schema struct {
		Required   []string                  `yaml:"required" json:"required"`
		Properties map[string]map[string]any `yaml:"properties" json:"properties"`
	}
	var spec struct {
		Components struct {
			Schemas map[string]schema `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(apispec.Spec, &spec); err != nil {
		t.Fatal(err)
	}
	var catalog struct {
		Defs map[string]schema `json:"$defs"`
	}
	if err := json.Unmarshal(stream.Schema, &catalog); err != nil {
		t.Fatal(err)
	}

	names := func(s schema) []string {
		var out []string
		for p := range s.Properties {
			out = append(out, p)
		}
		sort.Strings(out)
		return out
	}
	pascal := func(kind string) string {
		var b strings.Builder
		for _, w := range strings.Split(kind, "_") {
			b.WriteString(strings.ToUpper(w[:1]) + w[1:])
		}
		return b.String()
	}

	check := func(specName, kind string) {
		got, ok := spec.Components.Schemas[specName]
		if !ok {
			t.Errorf("the spec has no %s for the %s kind", specName, kind)
			return
		}
		want := catalog.Defs[kind]
		if !slices.Equal(names(got), names(want)) {
			t.Errorf("%s has %v, the catalog's %s has %v", specName, names(got), kind, names(want))
		}
		gotReq, wantReq := slices.Clone(got.Required), slices.Clone(want.Required)
		sort.Strings(gotReq)
		sort.Strings(wantReq)
		if !slices.Equal(gotReq, wantReq) {
			t.Errorf("%s requires %v, the catalog's %s requires %v", specName, gotReq, kind, wantReq)
		}
		// A field's values are held to the same enum and pattern on both
		// sides, so a client validating by either takes the same frames.
		// Each read through JSON, so YAML's values and JSON's compare alike
		// and a list never equals a string that prints the same.
		// An enum is a set, so its order is not compared.
		normal := func(v any) any {
			raw, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			var out any
			if err := json.Unmarshal(raw, &out); err != nil {
				t.Fatal(err)
			}
			if list, ok := out.([]any); ok {
				slices.SortFunc(list, func(a, b any) int { return strings.Compare(fmt.Sprint(a), fmt.Sprint(b)) })
			}
			return out
		}
		for field, w := range want.Properties {
			g := got.Properties[field]
			for _, rule := range []string{"enum", "pattern"} {
				if !reflect.DeepEqual(normal(g[rule]), normal(w[rule])) {
					t.Errorf("%s.%s has %s %v, the catalog's has %v", specName, field, rule, g[rule], w[rule])
				}
			}
		}
	}
	for _, k := range stream.Kinds() {
		check("SessionEvent"+pascal(string(k)), string(k))
	}
	check("SessionEventPart", "part")
}

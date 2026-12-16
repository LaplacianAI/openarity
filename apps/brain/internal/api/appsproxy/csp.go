package appsproxy

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// declared is what an app's page asked to reach (MCP Apps' `ui.csp`), as
// the dashboard passes it in the proxy's address: one parameter a domain.
type declared struct {
	connect, resource, frame, baseURI []string
}

// The most domains of each kind kept, and the longest; a page asking for
// more gets the first.
const (
	maxDomains     = 32
	maxDomainBytes = 260
)

// The schemes a declared domain may have: a socket only to connect.
var (
	pages   = []string{"https"}
	sockets = []string{"https", "wss"}
)

// declaredOf is what the proxy's query declares, each kind's domains
// checked and the rest of the query ignored.
func declaredOf(q url.Values) declared {
	return declared{
		connect:  domains(q["connect"], sockets),
		resource: domains(q["resource"], pages),
		frame:    domains(q["frame"], pages),
		baseURI:  domains(q["base"], pages),
	}
}

// A domain is an origin: a scheme, a host name of two labels or more of
// letters, digits and hyphens, its last with a letter in it, and a port at
// most. No address and no single label (localhost, a LAN name): a page
// reaches the internet, not what is near the browser showing it. A
// wildcard may stand for the first label only, and over at least two
// more, so *.example.com, never *.com. (A public suffix of two labels,
// such as *.co.uk, still passes: telling those apart needs the public
// suffix list.) Nothing here can end a CSP directive or add one.
// deployment/start-docker.sh holds HTTPS_APPS_HOST to the same label rule.
const label = `[a-z0-9]([a-z0-9-]*[a-z0-9])?`

var (
	domainPattern = regexp.MustCompile(`^(?P<scheme>[a-z]+)://(\*\.)?(?P<host>(` + label + `\.)+` + label + `)(:[0-9]{1,5})?$`)
	schemeGroup   = domainPattern.SubexpIndex("scheme")
	hostGroup     = domainPattern.SubexpIndex("host")
)

// domains is the well-formed of vs whose scheme is one of schemes,
// lowercased and in their order: one that is not is left out, so a page
// that asks wrongly reaches less, never more.
func domains(vs, schemes []string) []string {
	var out []string
	for _, v := range vs {
		v = strings.ToLower(strings.TrimSuffix(v, "/"))
		if len(out) == maxDomains || len(v) > maxDomainBytes {
			continue
		}
		m := domainPattern.FindStringSubmatch(v)
		if m == nil || !slices.Contains(schemes, m[schemeGroup]) || !named(m[hostGroup]) {
			continue
		}
		out = append(out, v)
	}
	return out
}

// named is whether host, two labels or more by the pattern, is a name and
// not an address: its last label has a letter in it.
func named(host string) bool {
	last := host[strings.LastIndexByte(host, '.')+1:]
	return strings.ContainsFunc(last, func(r rune) bool { return r >= 'a' && r <= 'z' })
}

// policy is the CSP an app's page runs under, as the spec has it: its own
// inline script and style, and the domains it declared, nothing else; no
// plugins or forms; framed by the dashboard alone.
func policy(d declared, dashboard string) string {
	orNone := func(vs []string, none string) string {
		if len(vs) == 0 {
			return none
		}
		return strings.Join(vs, " ")
	}
	sources := func(base string, vs []string) string {
		return strings.Join(append([]string{base}, vs...), " ")
	}
	return strings.Join([]string{
		"default-src 'none'",
		sources("script-src 'self' 'unsafe-inline'", d.resource),
		sources("style-src 'self' 'unsafe-inline'", d.resource),
		sources("img-src 'self' data:", d.resource),
		sources("font-src 'self'", d.resource),
		sources("media-src 'self' data:", d.resource),
		"connect-src " + orNone(d.connect, "'none'"),
		"frame-src " + orNone(d.frame, "'none'"),
		"base-uri " + orNone(d.baseURI, "'self'"),
		"object-src 'none'",
		"form-action 'none'",
		"frame-ancestors " + dashboard,
	}, "; ")
}

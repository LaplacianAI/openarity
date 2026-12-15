package appsproxy

import (
	"net/url"
	"regexp"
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

func declaredOf(q url.Values) declared {
	return declared{
		connect:  domains(q["connect"], true),
		resource: domains(q["resource"], false),
		frame:    domains(q["frame"], false),
		baseURI:  domains(q["base"], false),
	}
}

// A domain is an origin, https (or wss, to connect), its host's first label
// a wildcard at most: nothing that could end a CSP directive or widen one.
var domainPattern = regexp.MustCompile(`^(https|wss)://(\*\.)?[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*(:[0-9]{1,5})?$`)

// domains is the well-formed of vs, lowercased and in their order: one that
// is not is left out, so a page that asks wrongly reaches less, never more.
func domains(vs []string, sockets bool) []string {
	var out []string
	for _, v := range vs {
		v = strings.ToLower(strings.TrimSuffix(v, "/"))
		if len(out) == maxDomains || len(v) > maxDomainBytes || !domainPattern.MatchString(v) {
			continue
		}
		if strings.HasPrefix(v, "wss:") && !sockets {
			continue
		}
		out = append(out, v)
	}
	return out
}

// policy is the CSP an app's page runs under, as the spec has it: its own
// inline script and style, and the domains it declared, nothing else; no
// plugins or forms; framed by the dashboard alone.
func policy(d declared, frameBy string) string {
	or := func(vs []string, none string) string {
		if len(vs) == 0 {
			return none
		}
		return strings.Join(vs, " ")
	}
	with := func(base string, vs []string) string {
		return strings.Join(append([]string{base}, vs...), " ")
	}
	return strings.Join([]string{
		"default-src 'none'",
		with("script-src 'self' 'unsafe-inline'", d.resource),
		with("style-src 'self' 'unsafe-inline'", d.resource),
		with("img-src 'self' data:", d.resource),
		with("font-src 'self'", d.resource),
		with("media-src 'self' data:", d.resource),
		"connect-src " + or(d.connect, "'none'"),
		"frame-src " + or(d.frame, "'none'"),
		"base-uri " + or(d.baseURI, "'self'"),
		"object-src 'none'",
		"form-action 'none'",
		"frame-ancestors " + frameBy,
	}, "; ")
}

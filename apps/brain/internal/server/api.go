package server

import (
	"net"
	"net/http"
	"strings"

	"github.com/LaplacianAI/openarity/apps/brain/internal/middleware"
)

func (s *Server) apiHandler() http.Handler {
	root := http.NewServeMux()
	protected := http.NewServeMux()

	for _, r := range s.routers {
		if r.Public() {
			r.Register(root, s.guard)
			continue
		}
		r.Register(protected, s.guard)
	}

	authenticated := middleware.Authenticate(s.verifier)(middleware.ResolveUser(s.resolver, s.logger)(protected))

	root.HandleFunc("GET /healthz", s.healthz)
	root.HandleFunc("GET /readyz", s.readyz)
	root.Handle("/", authenticated)

	return canonicalHost(root)
}

// canonicalHost has the mux see a request's host as a browser names it:
// lowercase, with no trailing dot. The mux matches a host exactly, and a
// host-scoped route (the apps host's) must not be passed over for the
// API's by a request that spells its name another way.
func canonicalHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, port, err := net.SplitHostPort(r.Host)
		if err != nil {
			name, port = r.Host, ""
		}
		canonical := strings.TrimSuffix(strings.ToLower(name), ".")
		if canonical != name {
			r = r.Clone(r.Context())
			switch {
			case port != "":
				r.Host = net.JoinHostPort(canonical, port)
			default:
				r.Host = canonical
			}
		}
		next.ServeHTTP(w, r)
	})
}

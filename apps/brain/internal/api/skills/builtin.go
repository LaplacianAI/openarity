package skills

import (
	"net/http"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/skill/builtin"
)

// listBuiltin lists the skills the brain ships. A team adds one by importing
// its source.
func (h *handler) listBuiltin(w http.ResponseWriter, r *http.Request) {
	if _, ok := api.RequireTeam(w, r, h.logger); !ok {
		return
	}
	all := builtin.All()
	out := builtinList{Skills: make([]builtinSkill, len(all))}
	for i, s := range all {
		out.Skills[i] = builtinSkill{
			Name: s.Name, Source: s.Source(), Description: s.Description,
			Compatibility: s.Compatibility, License: s.License, SHA: s.SHA,
		}
	}
	api.WriteJSON(w, h.logger, http.StatusOK, out)
}

// updateAvailable reports whether a built-in skill's recorded version differs
// from the one this brain ships, so a sync would change it. That is usually an
// upgrade; after the brain is rolled back it is the older version. A skill the
// brain no longer ships has nothing to sync to.
func updateAvailable(source string, ref, sha *string) bool {
	if source != builtin.Kind || ref == nil || sha == nil {
		return false
	}
	// A ref that is not builtin:<name> parses as no name, which is not shipped.
	name, _ := builtin.Parse(*ref)
	s, ok := builtin.Find(name)
	return ok && s.SHA != *sha
}

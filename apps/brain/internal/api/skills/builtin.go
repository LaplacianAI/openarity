package skills

import (
	"net/http"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/skill/builtin"
)

// builtin lists the skills the brain ships. A team adds one by importing its
// source.
func (h *handler) builtin(w http.ResponseWriter, r *http.Request) {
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

// updateAvailable is a built-in skill whose recorded version is not the one
// the brain ships. A skill the brain no longer ships has nothing to update to.
func updateAvailable(source string, ref, sha *string) bool {
	if source != "builtin" || ref == nil || sha == nil {
		return false
	}
	s, ok := builtin.Find(*ref)
	return ok && s.SHA != *sha
}

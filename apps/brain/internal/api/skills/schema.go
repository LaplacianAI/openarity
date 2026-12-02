package skills

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

type summary struct {
	ID          uuid.UUID `json:"id"`
	TeamID      uuid.UUID `json:"team_id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Source      string    `json:"source"`
	// UpdateAvailable reports whether a built-in skill's version differs from
	// the one this brain ships; a sync takes the shipped one. Other sources
	// are not checked: knowing would mean fetching each one.
	UpdateAvailable bool      `json:"update_available"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// listed is a row of the skills list: the summary, and how many agents hold it.
type listed struct {
	summary
	AgentCount int64 `json:"agent_count"`
}

type file struct {
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	MediaType string `json:"media_type"`
}

type detail struct {
	summary
	License       *string         `json:"license,omitempty"`
	Compatibility *string         `json:"compatibility,omitempty"`
	Metadata      json.RawMessage `json:"metadata"`
	AllowedTools  *string         `json:"allowed_tools,omitempty"`
	SourceRef     *string         `json:"source_ref,omitempty"`
	SourceSHA     *string         `json:"source_sha,omitempty"`
	Body          string          `json:"body"`
	Files         []file          `json:"files"`
}

type skillCursor struct {
	CreatedAt time.Time `json:"c"`
	ID        uuid.UUID `json:"i"`
}

type importRequest struct {
	Source string `json:"source"`
}

// builtinSkill is one entry of the built-in catalog.
type builtinSkill struct {
	Name          string `json:"name"`
	Source        string `json:"source"`
	Description   string `json:"description"`
	Compatibility string `json:"compatibility"`
	License       string `json:"license"`
	SHA           string `json:"sha"`
}

// builtinList is the catalog of built-in skills.
type builtinList struct {
	Skills []builtinSkill `json:"skills"`
}

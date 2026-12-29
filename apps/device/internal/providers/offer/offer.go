// Package offer is what a provider of the smaller jobs offers: to hear people, or to make
// small decisions. It has what all of them share, which is how one is asked, and what can go
// wrong. Each of them is a folder beside this one.
package offer

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// Provider is one that does some of them, elsewhere.
type Provider struct {
	ID   string // what it is kept under: "sarvam"
	Name string // "Sarvam AI"

	Hears   *Hears
	Decides *Decides
	Says    *Says

	// Has is which models it has at the moment, for whoever this opens it for. With none it
	// does not tell: then they may name one that is not known here.
	Has func(ctx context.Context, a Access) ([]Model, error)

	// At is that it is wherever a person says, as their gateway is. Account is what else it
	// has to know of them, by the name that it has there; none with most.
	At      bool
	Account string
}

// Model is one that a provider has, by its name there, or one of its voices.
type Model struct {
	Name string
	// For is the job that it does (providers.Job), Other, or AVoice. It is empty where nobody
	// says.
	For  string
	Made int64 // when, in seconds since 1970, where that is told
	// Called is what people call a voice, where its name is a number, and Of the model that it
	// speaks by. With none it does by any.
	Called, Of string
}

const (
	Other  = "other" // a model that does none of these jobs
	AVoice = "voice" // no model: a voice that one speaks with
)

// Hears is how one hears people.
type Hears struct {
	Says   string   // what is told of it: "22 Indian languages, also mixed with English"
	Models []string // those known here. The first is taken where they choose none
	For    string   // the country whose languages it is made for, where it knows few others
	Ear    func(Access) speech.Ear
}

// Decides is how one makes small decisions.
type Decides struct {
	Says   string
	Models []string
	Model  func(Access) understand.Model
}

// Says is how one reads something out.
type Says struct {
	Says   string // what is told of it, as in Hears
	Models []string
	// In is whether one of its models has a voice for a language (speech.Languages).
	In func(model, language string) bool
	// Voiced is that each of its models is a voice, so that none is named beside it.
	Voiced bool
	Voice  func(Access) speech.Voice
}

// Speaks is Says.In for one whose models have a voice for these languages, by their first
// letters. Nobody here knows of another model which it has, and so that one is tried.
func Speaks(bases string, models ...string) func(model, language string) bool {
	all := strings.Fields(bases)
	return func(model, language string) bool {
		return !slices.Contains(models, model) || slices.Contains(all, speech.Base([]string{language}))
	}
}

// Access is what opens one, for one person.
type Access struct {
	Key     keys.Secret
	Account string
	Model   string
	Voice   string // the one that they chose, or none
	// Address is where it is, where a person says that (Provider.At).
	Address string
	// By is who asks it. None is as usual.
	By *http.Client
}

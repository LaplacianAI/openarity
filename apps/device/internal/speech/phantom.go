package speech

import (
	"regexp"

	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// phantoms are what ears that learned from films with subtitles hear in a noise. Nobody
// says that to their computer.
var phantoms = regexp.MustCompile(`(?i)^(?:(?:thank you|thanks)(?: (?:so|very) much)? for (?:watching|listening)(?: (?:this|the|my) video)?|(?:please )?(?:like and )?subscribe(?: to (?:my|the|our) channel)?|see you (?:in the )?next (?:video|time|one)|(?:sub(?:titles|titled)|captions|transcri(?:bed|ption)|translated) by .*|.*amara\.org.*|you|[^\pL\pM\pN]*)$`)

// Phantom is whether some words are none that anybody said.
func Phantom(said string) bool { return phantoms.MatchString(words.Plain(said)) }

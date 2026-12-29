package speech

import (
	"cmp"
	"slices"
	"testing"
)

// Each is there once, by its name, and is told as an ear takes it.
func TestTheLanguages(t *testing.T) {
	t.Parallel()
	if !slices.IsSortedFunc(Languages, func(a, b Language) int { return cmp.Compare(a.Name, b.Name) }) {
		t.Error("they are not by name")
	}
	seen := map[string]bool{}
	for _, l := range Languages {
		if seen[l.Code] || seen[l.Name] || len(l.Code) != 5 || l.Code[2] != '-' {
			t.Errorf("%+v", l)
		}
		seen[l.Code], seen[l.Name] = true, true
	}
}

func TestWhatASystemSpeaks(t *testing.T) {
	t.Parallel()
	for locale, want := range map[string]string{
		"en_IN": "en-IN", "en_US": "en-US", "en_US@rg=inzzzz": "en-IN", "en_US@calendar=buddhist;rg=gbzzzz": "en-GB", "en_US@rg=nzzzzz": "en-US", "en_US@rg=i": "en-US", "ta_IN@rg=uszzzz": "ta-IN", "en-GB": "en-GB", "en_NZ": "en-US", "ta_IN": "ta-IN",
		"zh-Hans-CN": "zh-CN", "zh_TW": "zh-CN", "pt_PT": "pt-PT", "pt_AO": "pt-BR", "de_AT": "de-DE", "es_419": "es-ES", "xx_YY": "en-US", "": "en-US", "C": "en-US",
	} {
		if got := Speaks(locale); got != want {
			t.Errorf("%q speaks %s, want %s", locale, got, want)
		}
	}
	for _, c := range []struct {
		all              []string
		base, forWhisper string
	}{{nil, "en", "en"}, {[]string{"ta-IN", "en-IN"}, "ta", "ta"}, {[]string{"or-IN"}, "or", ""}} {
		if base, for1 := Base(c.all), ForWhisper(c.all); base != c.base || for1 != c.forWhisper {
			t.Errorf("%q is %q, and for Whisper %q", c.all, base, for1)
		}
	}
}

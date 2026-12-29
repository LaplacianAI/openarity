package speech

import "strings"

// Language is one that people speak, as an ear is told (How.Languages) and as they know it.
type Language struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// Languages are those that people may choose, by name. Each is one that Whisper hears, but
// for Odia.
var Languages = []Language{
	{"ar-SA", "Arabic"},
	{"as-IN", "Assamese"},
	{"bn-IN", "Bengali"},
	{"bg-BG", "Bulgarian"},
	{"ca-ES", "Catalan"},
	{"zh-CN", "Chinese"},
	{"hr-HR", "Croatian"},
	{"cs-CZ", "Czech"},
	{"da-DK", "Danish"},
	{"nl-NL", "Dutch"},
	{"en-AU", "English (Australia)"},
	{"en-IN", "English (India)"},
	{"en-GB", "English (UK)"},
	{"en-US", "English (US)"},
	{"et-EE", "Estonian"},
	{"fi-FI", "Finnish"},
	{"fr-FR", "French"},
	{"de-DE", "German"},
	{"el-GR", "Greek"},
	{"gu-IN", "Gujarati"},
	{"he-IL", "Hebrew"},
	{"hi-IN", "Hindi"},
	{"hu-HU", "Hungarian"},
	{"id-ID", "Indonesian"},
	{"it-IT", "Italian"},
	{"ja-JP", "Japanese"},
	{"kn-IN", "Kannada"},
	{"ko-KR", "Korean"},
	{"lv-LV", "Latvian"},
	{"lt-LT", "Lithuanian"},
	{"ms-MY", "Malay"},
	{"ml-IN", "Malayalam"},
	{"mr-IN", "Marathi"},
	{"ne-NP", "Nepali"},
	{"no-NO", "Norwegian"},
	{"or-IN", "Odia"},
	{"fa-IR", "Persian"},
	{"pl-PL", "Polish"},
	{"pt-BR", "Portuguese (Brazil)"},
	{"pt-PT", "Portuguese (Portugal)"},
	{"pa-IN", "Punjabi"},
	{"ro-RO", "Romanian"},
	{"ru-RU", "Russian"},
	{"sr-RS", "Serbian"},
	{"sk-SK", "Slovak"},
	{"sl-SI", "Slovenian"},
	{"es-ES", "Spanish"},
	{"sw-KE", "Swahili"},
	{"sv-SE", "Swedish"},
	{"tl-PH", "Tagalog"},
	{"ta-IN", "Tamil"},
	{"te-IN", "Telugu"},
	{"th-TH", "Thai"},
	{"tr-TR", "Turkish"},
	{"uk-UA", "Ukrainian"},
	{"ur-IN", "Urdu"},
	{"vi-VN", "Vietnamese"},
	{"cy-GB", "Welsh"},
}

// Speaks is the one of them that a system in such a language and region is likely used in:
// "ta_IN" is Tamil. Of one that is not known it is English.
func Speaks(locale string) string {
	locale, more, _ := strings.Cut(strings.ReplaceAll(locale, "_", "-"), "@")
	parts := strings.Split(locale, "-") // "zh-Hans-CN" has one for how it is written
	base, country := parts[0], parts[len(parts)-1]
	if _, region, is := strings.Cut(more, "rg="); is && len(region) >= 2 { // "en_US@rg=inzzzz" is in India
		country = strings.ToUpper(region[:2])
	}
	code := base + "-" + country
	near := ""
	for _, l := range Languages {
		if l.Code == code {
			return code
		}
		if near == "" && Base([]string{l.Code}) == base && base != "en" {
			near = l.Code
		}
	}
	if near == "" {
		return "en-US"
	}
	return near
}

// Base is the first of some languages, of which most know only the first letters: "en" of
// "en-IN". With none it is English.
func Base(languages []string) string {
	if len(languages) == 0 {
		return "en"
	}
	base, _, _ := strings.Cut(languages[0], "-")
	return base
}

// ForWhisper is Base as Whisper is told it. It is none where it does not know that one, and
// has to find out by itself.
func ForWhisper(languages []string) string {
	if base := Base(languages); base != "or" {
		return base
	}
	return ""
}

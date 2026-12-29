package speech

import (
	"slices"
	"strings"
	"testing"
)

// It is said as it is written: each sentence as soon as it is whole, and nothing that is none.
func TestWhatIsSaidOfAnAnswer(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		text string
		want []string
	}{
		"two sentences":        {"Priya asks about Friday. She needs to know by noon.", []string{"Priya asks about Friday.", "She needs to know by noon."}},
		"a word with a stop":   {"Ask Dr. Rao, e.g. on Monday. He is in at 9.30 a.m. on most days.", []string{"Ask Dr. Rao, e.g. on Monday.", "He is in at 9.30 a.m. on most days."}},
		"a version":            {"It runs v1.2 now. That is all.", []string{"It runs v1.2 now.", "That is all."}},
		"no blank after it":    {"See main.go for it", []string{"See main.go for it"}},
		"three dots":           {"Let me see… It is there.", []string{"Let me see…", "It is there."}},
		"it goes on":           {"Is it there? yes, it is.", []string{"Is it there? yes, it is."}},
		"in quotes":            {"She wrote “Friday works.” Then she left.", []string{"She wrote “Friday works.”", "Then she left."}},
		"as it is set":         {"## What is **new**\n- the `room` is booked\n- _lunch_ is at one, see [the plan](https://example.com/a?b=c)\n", []string{"What is new", "the room is booked", "lunch is at one, see the plan"}},
		"a list with numbers":  {"1. Open the mail.\n2. Reply.\n", []string{"Open the mail.", "Reply."}},
		"an address":           {"It is at https://example.com/a/b?c=d now.", []string{"It is at a link now."}},
		"code":                 {"Run this:\n```sh\nmake test. Now.\n```\nThen look.", []string{"Run this:", "Then look."}},
		"a table":              {"Here:\n| a | b |\n|---|---|\n| 1 | 2 |\nThat is it.", []string{"Here:", "That is it."}},
		"a line between":       {"One.\n\n---\n\nTwo.", []string{"One.", "Two."}},
		"pictures":             {"Done ✅ 🎉\n👍\nBye.", []string{"Done", "Bye."}},
		"Tamil":                {"ப்ரியா வெள்ளிக்கிழமை பற்றி கேட்கிறார். மதியத்திற்குள் சொல்ல வேண்டும்.", []string{"ப்ரியா வெள்ளிக்கிழமை பற்றி கேட்கிறார்.", "மதியத்திற்குள் சொல்ல வேண்டும்."}},
		"Hindi":                {"प्रिया शुक्रवार के बारे में पूछती है। उसे दोपहर तक जानना है।", []string{"प्रिया शुक्रवार के बारे में पूछती है।", "उसे दोपहर तक जानना है।"}},
		"Japanese":             {"金曜日で大丈夫です。昼までに知らせます。", []string{"金曜日で大丈夫です。", "昼までに知らせます。"}},
		"nothing":              {" \n\n", nil},
		"names with an accent": {"José is in. Émile is not.", []string{"José is in.", "Émile is not."}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, size := range []int{1, 3, 1000} { // however much comes at once
				var s Sentences
				var got []string
				for piece := range slices.Chunk([]rune(c.text), size) {
					got = append(got, s.Add(string(piece))...)
				}
				if got = append(got, s.End()...); !slices.Equal(got, c.want) {
					t.Errorf("%d letters at once: %q, want %q", size, got, c.want)
				}
			}
		})
	}
}

// No voice is given more than it takes. A sentence that is longer is cut at a comma, at a blank
// where there is none, and at last anywhere.
func TestASentenceThatIsTooLong(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		text string
		want []string
	}{
		"as long as it may be": {strings.Repeat("a", 199) + ".", []string{strings.Repeat("a", 199) + "."}},
		"at a comma":           {strings.Repeat("ab ", 40) + "here, " + strings.Repeat("cd ", 40) + "there.", []string{strings.Repeat("ab ", 40) + "here,", strings.Repeat("cd ", 40) + "there."}},
		"at a blank":           {"Now, " + strings.Repeat("abcd ", 60) + "end.", []string{"Now," + strings.Repeat(" abcd", 39), strings.Repeat("abcd ", 21) + "end."}},
		"anywhere":             {strings.Repeat("அ", 450) + ".", []string{strings.Repeat("அ", 200), strings.Repeat("அ", 200), strings.Repeat("அ", 50) + "."}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var s Sentences
			if got := append(s.Add(c.text), s.End()...); !slices.Equal(got, c.want) {
				t.Errorf("it says %q, want %q", got, c.want)
			}
		})
	}
}

// The first sentence is there while the second is written.
func TestASentenceIsSaidOnceItIsWhole(t *testing.T) {
	t.Parallel()
	var s Sentences
	for i, c := range []struct{ more, want string }{
		{"Priya asks", ""}, {" about Friday", ""}, {".", ""}, {" ", ""}, {"S", "Priya asks about Friday."}, {"he needs to know by noon", ""}, {"\n", "She needs to know by noon"}, {"Fine", ""},
	} {
		if got := strings.Join(s.Add(c.more), "|"); got != c.want {
			t.Errorf("%d: after %q it says %q, want %q", i, c.more, got, c.want)
		}
	}
	if got := s.End(); !slices.Equal(got, []string{"Fine"}) || len(s.End()) != 0 {
		t.Errorf("at the end it says %q", got)
	}
}

func TestWhichLanguageItIsWrittenIn(t *testing.T) {
	t.Parallel()
	india := []string{"en-IN", "ta-IN"}
	for text, c := range map[string]struct {
		speaks []string
		want   string
	}{
		"Priya asks about Friday.": {india, "en-IN"},
		"ப்ரியா வெள்ளிக்கிழமை பற்றி கேட்கிறார்.":    {india, "ta-IN"},
		"Slack-ல Priya-வுக்கு reply அனுப்பியாச்சு.": {india, "ta-IN"},
		"Slack-ல Priya Nair கேட்கிறார்.":            {india, "ta-IN"}, // most of its letters are Latin
		"உங்கள் பெயர் Shri.":                        {[]string{"en-US"}, "ta-IN"},
		"प्रिया पूछती है।":                          {india, "hi-IN"},
		"प्रिया विचारते.":                           {[]string{"en-IN", "mr-IN"}, "mr-IN"},
		"Alles ist erledigt.":               {[]string{"de-DE", "en-US"}, "de-DE"},
		"All is done.":                      {[]string{"ta-IN", "en-IN"}, "en-IN"},
		"All is well.":                      {[]string{"ta-IN"}, "en-US"},
		"金曜日で大丈夫です。":                        {nil, "ja-JP"},
		"星期五可以。":                            {nil, "zh-CN"},
		"星期五可以":                             {[]string{"ja-JP"}, "ja-JP"},
		"금요일 괜찮아요.":                         {nil, "ko-KR"},
		"Всё готово.":                       {[]string{"uk-UA"}, "uk-UA"},
		"42":                                {india, "en-IN"},
		"She needs to know by noon.":        {[]string{"fr-FR", "en-US"}, "en-US"},
		"Elle attend jusqu’à midi.":         {[]string{"en-US", "fr-FR"}, "fr-FR"},
		"Das ist erledigt, und Kim war da.": {[]string{"en-US", "de-DE"}, "de-DE"},
		"The build is red.":                 {[]string{"de-DE"}, "en-US"},
		"Build failed.":                     {[]string{"en-US", "de-DE"}, "en-US"},
		"Meeting moved.":                    {[]string{"en-US", "fr-FR"}, "en-US"},
		"Tests laufen.":                     {[]string{"de-DE", "en-US"}, "de-DE"},
		"Kim hat das Release von The Verge für heute nochmal verschoben.": {[]string{"en-US", "de-DE"}, "de-DE"},
		"Bonjour Priya": {[]string{"en-IN"}, "en-IN"},
		"The mail from ப்ரியா Nair is about the meeting on Friday": {india, "en-IN"},
	} {
		if got := Written(text, c.speaks); got != c.want {
			t.Errorf("%q, to whom speaks %q, is in %s, want %s", text, c.speaks, got, c.want)
		}
	}
}

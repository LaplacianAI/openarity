package shell

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// The window is another program, and on a Mac in another language. What goes between the
// two is in two files that the tests of both read (mac/app/Tests), so that neither can
// call a thing by another name alone.

// all is something of everything that can be on show.
var all = Shows{
	Linked:  &Linked{Server: "https://openarity.example.com", Team: "Acme", Person: "Sam", Answers: "Just talk, and Max answers."},
	Browser: true, Page: "https://openarity.example.com/ui/link", Why: "it said no", Voice: &Voice{On: true, Comes: true, Talks: true, Words: "Reply to"}, Coming: &Coming{Many: 2, Got: 412, Of: 1076, Waits: true, Why: "no room", Without: "You can type."},
	Models: &Models{
		Hears: &Work{By: "gateway", Model: "whisper-1", MS: 640, Why: "Your gateway does not answer", Who: []Who{
			{ID: "here", Name: "Whisper small", Says: "264 MB", Here: true},
			{ID: "here", Name: "Whisper large v3 turbo", Says: "437 of 874 MB", Here: true, Of: "ggerganov/whisper.cpp/ggml-large-v3-turbo-q8_0.bin", Gets: true, Comes: true, Failed: true, Page: "https://huggingface.co/ggerganov/whisper.cpp", Licence: "mit"},
			{ID: "sarvam", Name: "Sarvam AI", Says: "22 Indian languages", Models: []string{"saaras:v4"}, Others: []string{"bulbul:v4"}, Voices: []AVoice{{ID: "a", Name: "b", Of: "c"}}, Voiced: true, Key: true, Last: "3f2a"},
			{ID: "gateway", Name: "Your gateway", Says: "LiteLLM", Wants: "Address", Where: "https://gateway.example.com", At: true},
		}},
		Decides: Work{By: "rules", Model: "small", MS: 210, Why: "it is locked", Who: []Who{{ID: "rules", Name: "Rules only", Says: "No model", Here: true, Of: "a/b.bin", Gets: true, Comes: true, Failed: true, Page: "https://huggingface.co/a", Licence: "mit", Models: []string{"small"}, Others: []string{"large"}, Voices: []AVoice{{ID: "a", Name: "b", Of: "c"}}, Voiced: true, Key: true, Last: "9c1e", Wants: "Account ID", Where: "a1", At: true}}},
		Says: &Work{By: "elevenlabs", Model: "eleven_v4 x7", MS: 420, Why: "there is no credit left", Who: []Who{
			{ID: "here", Name: "Voices of macOS", Says: "Rishi for English", Here: true},
			{
				ID: "elevenlabs", Name: "ElevenLabs", Says: "Multilingual v2", Of: "a/b.bin", Gets: true, Comes: true, Failed: true, Page: "https://huggingface.co/a", Licence: "mit", Models: []string{"eleven_v4"}, Others: []string{"scribe_v2"}, Key: true, Last: "77ab", Wants: "Account", Where: "a1", At: true,
				Voices: []AVoice{{ID: "x7", Name: "Sam’s own", Of: "eleven_v4"}}, Voiced: true,
			},
		}},
		Reads:     true,
		Speaks:    []string{"en-IN", "ta-IN"},
		Languages: []speech.Language{{Code: "en-IN", Name: "English (India)"}, {Code: "ta-IN", Name: "Tamil"}},
		Names:     true,
		Known:     []Known{{Name: "Meenakshi", Fixed: "2026-12-30", Times: 12}, {Name: "Aruvi"}},
		Spells:    true,
		Unknown:   "“Yes” is an answer or a number.",
		Try:       &Try{For: "hears", By: "sarvam", Model: "saaras:v4", Went: WentLate, Title: "Open Slack", Text: "Heard in 1.4 s.", Do: DoMic},
		Shelf:     true,
		Look: &Look{
			For: "hears", Text: "a/b", Went: WentWell, Why: "It has PyTorch files.", Unknown: true, Names: []string{"a/b"}, With: "whisper", Of: "a/b/ggml-model.bin", Does: "hearing, in Tamil", Size: "1.5 GB",
			Licence: "cc-by-nc-4.0", Home: true, Page: "https://huggingface.co/a/b", Files: []AFile{{ID: "a/b/ggml-model.bin", Name: "ggml-model.bin", Size: "1.5 GB"}},
		},
	},
	Lost: true, Allowed: true, May: true, Busy: true,
	Talk: []Entry{
		{ID: 3, Kind: Said, Text: "Reply to Priya", Aloud: true, Mends: []understand.Mend{{At: 9, Name: "Priya", Heard: "Prea"}}},
		{ID: 4, Kind: Agent, Who: "Max", Text: "On it.", Aloud: true},
		{ID: 5, Kind: Step, Who: "Max", In: "Mail", Text: "Pressed “Reply”", MS: 84},
		{ID: 6, Kind: Now, Who: "Max", In: "Mail", Text: "Presses “Send”"},
		{ID: 7, Kind: Note, Title: "Slack is off", Text: "Agents may not use it.", Do: DoApp, Of: "Slack"},
	},
	Behind: []Behind{{ID: "r8 1", Who: "Max", Text: "Gmail search messages", Since: 1798532400000}},
	Right:  &Right{Of: "3", Names: []string{"Priya Nair"}},
	Ask: &Ask{
		ID: 8, Title: "“Friday works.” Send it to Priya?", Body: []Part{{Text: "Friday works."}, {What: "to", Text: "priya@example.com"}},
		Small: "Asked each time.", Yes: "Send", No: "No", Later: "When I pause", App: "Mail", Again: true, Ring: &Box{X: 1.5, Y: 2, W: 90, H: 28}, Spot: []byte("a picture"),
	},
	Kept: "Hello", Apps: []App{{Name: "Mail", May: true, Since: "2026-12-24", Sees: true, Seen: true}},
	Asks:  Asks{Way: WayFull, Until: 1798536000000},
	Hour:  &Hour{Minutes: 60, Moments: true},
	Alone: &Alone{Watches: []Set{{ID: "w1", Name: "Export", Text: "Mail, every minute, last look 10:41", On: true}}, Times: []Set{{ID: "s1", Name: "Report", Text: "next today at 17:00, with Max", On: true}}, After: true, Stays: true}, Left: LeftQuiet,
	Homes: []Home{{ID: "2", Is: "Acme, in Chrome", Said: []string{"open my tasks", "what is due today"}}},
	Aim:   &Aim{ID: 9, X: 412, Y: 300, ToX: 690, ToY: 360}, Waits: &Waits{Who: "Max", App: "Blender"},
}

func TestWhatIsShownIsToldAsAWindowReadsIt(t *testing.T) {
	t.Parallel()
	whole(t, reflect.ValueOf(all), "Shows")
	got, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/shows.json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytes.TrimSpace(want), got) {
		t.Errorf("it is told as\n%s\nand testdata/shows.json has\n%s", got, want)
	}
}

// whole fails where something is not set, as the file would not show it then.
func whole(t *testing.T, v reflect.Value, at string) {
	t.Helper()
	switch {
	case v.Kind() == reflect.Pointer && !v.IsNil():
		whole(t, v.Elem(), at)
	case v.Kind() == reflect.Struct:
		for i := range v.NumField() {
			whole(t, v.Field(i), at+"."+v.Type().Field(i).Name)
		}
	case v.Kind() == reflect.Slice && v.Len() > 0 && v.Type().Elem().Kind() == reflect.Struct: // each field in one of them at least
		for i := range v.Type().Elem().NumField() {
			set := slices.ContainsFunc(slices.Collect(v.Seq()), func(k reflect.Value) bool { return !v.Index(int(k.Int())).Field(i).IsZero() })
			if !set {
				t.Errorf("%s.%s is not set in any", at, v.Type().Elem().Field(i).Name)
			}
		}
	case v.IsZero():
		t.Errorf("%s is not set", at)
	}
}

func TestWhatTheyDoIsHeardAsAWindowWritesIt(t *testing.T) {
	t.Parallel()
	lines, err := os.ReadFile("testdata/does.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	want := []Does{
		{Do: DoSay, Text: "make it Saturday", Ask: 8, MS: 900},
		{Do: DoAnswer, Yes: true, Ask: 8, MS: 900},
		{Do: DoAnswer, Ask: 8, MS: 900},
		{Do: DoAnswer, Later: true, Ask: 8, MS: 900},
		{Do: DoAgain},
		{Do: DoStop},
		{Do: DoStop, Text: "r8 1"},
		{Do: DoLink, Text: "openarity.example.com"},
		{Do: DoUnlink},
		{Do: DoForget},
		{Do: DoAllow},
		{Do: DoMay, Yes: true},
		{Do: DoApp, Text: "Slack", Yes: true},
		{Do: DoSees, Text: "Blender", Yes: true},
		{Do: DoHome, By: "2", Text: "Notes"},
		{Do: DoHome, By: "2"},
		{Do: DoAsks, Text: "auto"},
		{Do: DoAsks, Text: "full", Yes: true},
		{Do: DoKeeps, Text: "60"},
		{Do: DoForgets},
		{Do: DoMoments, Yes: true},
		{Do: DoWatches, By: "w1", Yes: true},
		{Do: DoBegins, By: "s1", Yes: true},
		{Do: DoAfter, Yes: true},
		{Do: DoLeave},
		{Do: DoBack},
		{Do: DoPictures},
		{Do: DoHear, Yes: true},
		{Do: DoHear},
		{Do: DoMic},
		{Do: DoPick, For: "hears", By: "sarvam", Text: "saaras:v4"},
		{Do: DoTry, For: "hears", By: "sarvam", Text: "saaras:v4", Yes: true},
		{Do: DoTry},
		{Do: DoHas, By: "sarvam"},
		{Do: DoKey, By: "sarvam", Key: "3f2a"},
		{Do: DoWhere, By: "gateway", Text: "https://gateway.example.com"},
		{Do: DoSpeak, Text: "en-IN ta-IN"},
		{Do: DoNames, Yes: true},
		{Do: DoRead, Yes: true},
		{Do: DoRead},
		{Do: DoHush},
		{Do: DoKnow, Text: "Meenakshi", Yes: true},
		{Do: DoKnow, Text: "Meenakshi"},
		{Do: DoSpell, Yes: true},
		{Do: DoSpell},
		{Do: DoRight, By: "3", Text: "Ask Meenakshi"},
		{Do: DoRight, By: "3", Text: "Ask Meenakshi", Yes: true, Names: []string{"Meenakshi"}},
		{Do: DoLook, For: "hears", Text: "whisper tamil"},
		{Do: DoGet, For: "hears", Text: "a/b/ggml-model.bin"},
		{Do: DoDrop, For: "hears", Text: "a/b/ggml-model.bin"},
	}
	var got []Does
	for line := range strings.Lines(string(lines)) {
		d := json.NewDecoder(strings.NewReader(line))
		d.DisallowUnknownFields()
		var does Does
		if err := d.Decode(&does); err != nil {
			t.Fatalf("%s: %v", line, err)
		}
		got = append(got, does)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("heard %+v, want %+v", got, want)
	}
}

package speech

import "testing"

// Its own voice comes back out of the loudspeaker, by an ear that gets some of it wrong. That
// is nothing they said, and what they say on top of it is.
func TestWhatIsTheirs(t *testing.T) {
	t.Parallel()
	const said = "I looked it up. Priya asks about Friday, and she waits until noon."
	for heard, want := range map[string]string{
		"Priya asks": "", "about Friday and she waits": "", "asks about Friday": "", "Priya": "", "it up Priya asks about Friday": "",
		"Priya asks about Friday and she weights until noon.": "", "Pria asks about Friday, and she waits": "", "asks about Friday and she waits until new": "",
		"": "", "tell Priya": "tell Priya", "stop": "stop", "sks about": "sks about",
		"Priya asks about Friday no wait": "no wait", "Priya asks about Friday and she weights until noon. Stop.": "Stop.",
		"tell Priya that Friday works": "tell Priya that Friday works", "Priya can wait": "Priya can wait", "Friday is fine": "Friday is fine",
		"Pria asks a bout Fry day": "Pria asks a bout Fry day", // which nobody can tell
	} {
		if got, _ := Theirs(heard, said); got != want {
			t.Errorf("of %q they said %q, want %q", heard, got, want)
		}
	}
	if got, _ := Theirs("Stop.", "I can stop it."); got != "Stop." {
		t.Errorf("they stop it, and it hears %q", got)
	}
	if got, after := Theirs("Priya asks", ""); got != "Priya asks" || !after {
		t.Errorf("where it said nothing they said %q", got)
	}
}

// What comes after its own words is surely theirs where these were heard to their end.
func TestWhatCameAfterItsOwn(t *testing.T) {
	t.Parallel()
	const said = "Priya asks about Friday, and she waits until noon."
	for heard, want := range map[string]bool{
		"Priya asks about Friday and she waits until noon. Yes, please.": true, "asks about Friday, and she waits until noon tell her yes": true,
		"Priya asks about Friday and she waits until noon": true, "Priya asks about Friday no wait": false, "Priya asks about Friday, and she waits until new neon": false, "tell Priya": false,
	} {
		if _, after := Theirs(heard, said); after != want {
			t.Errorf("%q: after its own %v, want %v", heard, after, want)
		}
	}
}

func TestWhatAnEchoSounds(t *testing.T) {
	t.Parallel()
	for heard, want := range map[string]bool{
		"Thanks.": true, "Yeah": true, "Hello!": true, "Bye bye.": true, "Thank you for watching": true, "": true,
		"yes": false, "no": false, "stop": false, "thanks, and open Slack": false, "hello Max": false,
	} {
		if got := Echo(heard); got != want {
			t.Errorf("%q is an echo: %v, want %v", heard, got, want)
		}
	}
}

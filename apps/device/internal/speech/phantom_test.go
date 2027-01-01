package speech

import "testing"

func TestWhatNobodySaid(t *testing.T) {
	t.Parallel()
	for said, want := range map[string]bool{
		"Thank you for watching!": true, "Thanks for watching.": true, "Thank you so much for watching this video": true, "Please subscribe to my channel.": true,
		"Subtitles by the Amara.org community": true, "you": true, " . ": true, "": true, "See you in the next video!": true,
		"வணக்கம் சொல்லு": false, "हाँ भेज दो": false, "привет": false, "はい": false, "نعم": false, "4": false, "।": true, "…?": true,
		"Thank you": false, "Subscribe me to the build": false, "yes": false, "you decide": false, "Thank Priya for watching the build": false, "See you next Friday": false,
	} {
		if got := Phantom(said); got != want {
			t.Errorf("%q: %v, want %v", said, got, want)
		}
	}
}

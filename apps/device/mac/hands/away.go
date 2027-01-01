//go:build darwin

package hands

/*
#include <ApplicationServices/ApplicationServices.h>

// away_locked is whether the screen is locked, or somebody else is signed in at it.
static int away_locked(void) {
	CFDictionaryRef now = CGSessionCopyCurrentDictionary();
	if (now == NULL) return 1; // no session with a screen
	CFBooleanRef here = CFDictionaryGetValue(now, kCGSessionOnConsoleKey);
	CFBooleanRef locked = CFDictionaryGetValue(now, CFSTR("CGSSessionScreenIsLocked"));
	int out = (here != NULL && !CFBooleanGetValue(here)) || (locked != NULL && CFBooleanGetValue(locked));
	CFRelease(now);
	return out;
}

// away_since is for how many seconds nobody touched the mouse or the keys. What a program does with them is
// not in it.
static double away_since(void) {
	return CGEventSourceSecondsSinceLastEventType(kCGEventSourceStateHIDSystemState, kCGAnyInputEventType);
}
*/
import "C"

import "time"

// Away is whether the Mac is locked, and how long nobody touched it.
func Away() (locked bool, since time.Duration) {
	return C.away_locked() != 0, time.Duration(float64(C.away_since()) * float64(time.Second))
}

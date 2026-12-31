//go:build darwin

#include <math.h>
#include <time.h>
#include <unistd.h>
#include "see.h"

// When the person last did something, as far as it is known: macOS counts what is sent here as theirs.
static double theirs, sent;

// now goes on evenly, whatever becomes of the time of day.
static double now(void) { return (double)clock_gettime_nsec_np(CLOCK_UPTIME_RAW) / NSEC_PER_SEC; }

static double last(void) { return now() - CGEventSourceSecondsSinceLastEventType(kCGEventSourceStateCombinedSessionState, kCGAnyInputEventType); }

// ours is how long after one of ours macOS may count it.
static const double ours = .06;

// pressed is that the left button is down by ours: between two places of a way others have the first thread.
static bool pressed;

// held is whether they hold a button down, which says nothing more until it is let go.
static bool held(void) {
	for (CGMouseButton b = pressed ? kCGMouseButtonRight : kCGMouseButtonLeft; b <= kCGMouseButtonCenter; b++)
		if (CGEventSourceButtonState(kCGEventSourceStateCombinedSessionState, b)) return true;
	return false;
}

double mouse_rests(void) {
	if (held()) return theirs = now(), 0;
	double at = last();
	if (!sent || at > sent + ours) theirs = at;
	return now() - theirs;
}

void mouse_ours(void) {
	mouse_rests(); // what they did before it
	sent = now();
}

static void post(CGEventType type, CGPoint at, CGMouseButton button, int count) {
	CGEventRef e = CGEventCreateMouseEvent(NULL, type, at, button);
	if (count) CGEventSetIntegerValueField(e, kCGMouseEventClickState, count);
	CGEventSetFlags(e, 0); // what they hold down is no part of it
	CGEventPost(kCGHIDEventTap, e);
	CFRelease(e);
	sent = now();
}

// isfree is whether a click there is one in the window.
static bool isfree(uint32_t window, CGPoint at) { return window && see_whose(at) == window; }

static CGPoint pointer(void) {
	CGEventRef e = CGEventCreate(NULL);
	CGPoint at = CGEventGetLocation(e);
	CFRelease(e);
	return at;
}

CGPoint mouse_at(void) { return pointer(); }

void mouse_goes(CGPoint at) {
	CGWarpMouseCursorPosition(at);
	CGAssociateMouseAndMouseCursorPosition(1); // or macOS holds their own mouse still for a moment
	sent = now();
}

// taken is whether they moved the mouse from where it was left.
static bool taken(CGPoint left) {
	CGPoint is = pointer();
	if (fabs(is.x - left.x) <= 3 && fabs(is.y - left.y) <= 3) return false;
	theirs = now(), sent = 0; // they have it
	return true;
}

int mouse_down(uint32_t window, CGPoint at, bool holds) {
	if (!isfree(window, at)) return 1;
	mouse_ours();
	post(kCGEventMouseMoved, at, kCGMouseButtonLeft, 0);
	usleep(16000);
	post(kCGEventLeftMouseDown, at, kCGMouseButtonLeft, 1);
	pressed = true;
	usleep(holds ? 40000 : 16000);
	return 0;
}

// came is where the pointer is, once the last event had the time to move it: it comes after that.
static CGPoint came(CGPoint at) {
	CGPoint is = pointer();
	if (hypot(is.x - at.x, is.y - at.y) <= 3) return is;
	usleep(12000);
	return pointer();
}

int mouse_on(uint32_t window, CGPoint from, CGPoint to) {
	came(from);
	if (taken(from)) return 2;
	int looks = 1 + (int)(hypot(to.x - from.x, to.y - from.y) / 40);
	if (looks > 30) looks = 30;
	for (int k = 1; k <= looks; k++) {
		double by = (double)k / looks;
		if (!isfree(window, CGPointMake(from.x + (to.x - from.x) * by, from.y + (to.y - from.y) * by))) return 1;
	}
	int parts = 1 + (int)(hypot(to.x - from.x, to.y - from.y) / 12); // so that a bend is one
	if (parts > 80) parts = 80;
	for (int k = 1; k <= parts; k++) {
		double by = (double)k / parts;
		post(kCGEventLeftMouseDragged, CGPointMake(from.x + (to.x - from.x) * by, from.y + (to.y - from.y) * by), kCGMouseButtonLeft, 1);
		usleep(4000);
	}
	return 0;
}

// It lets go where it came to, and not where the person may have moved the pointer: nobody has looked
// at what is there. The event takes the pointer along, so they get it back where they had it.
bool mouse_up(CGPoint at, bool holds) {
	usleep(holds ? 40000 : 16000);
	CGPoint is = came(at);
	bool took = taken(at);
	post(kCGEventLeftMouseUp, at, kCGMouseButtonLeft, 1);
	pressed = false;
	usleep(16000);
	if (took) mouse_goes(is);
	return took || taken(at);
}

int mouse_does(uint32_t window, int what, CGPoint at, CGPoint to, int times, int by) {
	if (!isfree(window, at) || (what == mouse_drag && !isfree(window, to))) return 1;
	CGPoint back = pointer();
	mouse_ours();
	post(kCGEventMouseMoved, at, kCGMouseButtonLeft, 0);
	usleep(16000); // some take a click only where the pointer is already
	switch (what) {
	case mouse_click:
		for (int i = 1; i <= times; i++) {
			post(kCGEventLeftMouseDown, at, kCGMouseButtonLeft, i);
			usleep(20000); // an app that draws itself looks at the mouse now and then
			post(kCGEventLeftMouseUp, at, kCGMouseButtonLeft, i);
			usleep(20000);
		}
		break;
	case mouse_right:
		post(kCGEventRightMouseDown, at, kCGMouseButtonRight, 1);
		usleep(20000);
		post(kCGEventRightMouseUp, at, kCGMouseButtonRight, 1);
		break;
	case mouse_drag: {
		int steps = 4 + (int)(hypot(to.x - at.x, to.y - at.y) / 25);
		if (steps > 40) steps = 40;
		post(kCGEventLeftMouseDown, at, kCGMouseButtonLeft, 1);
		usleep(40000);
		for (int i = 1; i <= steps; i++) {
			double way = (double)i / steps;
			post(kCGEventLeftMouseDragged, CGPointMake(at.x + (to.x - at.x) * way, at.y + (to.y - at.y) * way), kCGMouseButtonLeft, 1);
			usleep(10000);
		}
		usleep(40000);
		post(kCGEventLeftMouseUp, to, kCGMouseButtonLeft, 1);
		break;
	}
	case mouse_wheel: {
		CGEventRef w = CGEventCreateScrollWheelEvent(NULL, kCGScrollEventUnitPixel, 1, by);
		CGEventSetLocation(w, at);
		CGEventSetFlags(w, 0);
		CGEventPost(kCGHIDEventTap, w);
		CFRelease(w);
		sent = now();
		break;
	}
	case mouse_hover:
		return 0; // what comes up under the pointer goes with it, so it stays
	}
	usleep(16000);
	if (!taken(what == mouse_drag ? to : at)) mouse_goes(back);
	return 0;
}

//go:build darwin

#include <math.h>
#include <unistd.h>
#include "see.h"

// When the person last did something, as far as it is known: macOS counts what is sent here as theirs.
static double theirs, sent;

static double now(void) { return CFAbsoluteTimeGetCurrent(); }

static double last(void) { return now() - CGEventSourceSecondsSinceLastEventType(kCGEventSourceStateCombinedSessionState, kCGAnyInputEventType); }

// ours is how long after one of ours macOS may count it.
static const double ours = .06;

double mouse_rests(void) {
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

// uppermost is whether of all windows that lie there the first is the program's.
static int uppermost(int pid, CGPoint at) {
	int is = 0;
	CFArrayRef all = CGWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID);
	for (CFIndex i = 0; all && i < CFArrayGetCount(all); i++) {
		CFDictionaryRef w = CFArrayGetValueAtIndex(all, i), box = CFDictionaryGetValue(w, kCGWindowBounds);
		CFNumberRef owner = CFDictionaryGetValue(w, kCGWindowOwnerPID);
		CGRect r;
		int whose = 0;
		if (!box || !owner || !CGRectMakeWithDictionaryRepresentation(box, &r) || !CGRectContainsPoint(r, at)) continue;
		CFNumberGetValue(owner, kCFNumberIntType, &whose);
		is = whose == pid;
		break;
	}
	if (all) CFRelease(all);
	return is;
}

// isfree is whether nothing of another program lies there. An app that draws itself may not tell
// that the place is its own, and what lies uppermost may let the mouse through: one of both is enough.
static int isfree(int pid, CGPoint at) {
	if (uppermost(pid, at)) return 1;
	AXUIElementRef every = AXUIElementCreateSystemWide(), there = NULL;
	pid_t whose = 0;
	if (AXUIElementCopyElementAtPosition(every, at.x, at.y, &there) == kAXErrorSuccess && there) AXUIElementGetPid(there, &whose);
	if (there) CFRelease(there);
	CFRelease(every);
	return whose == pid;
}

int mouse_does(int pid, int what, CGPoint at, CGPoint to, int times, int by) {
	if (!isfree(pid, at) || (what == mouse_drag && !isfree(pid, to))) return 1;
	CGEventRef e = CGEventCreate(NULL);
	CGPoint back = CGEventGetLocation(e);
	CFRelease(e);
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
	CGWarpMouseCursorPosition(back);
	CGAssociateMouseAndMouseCursorPosition(1); // or macOS holds their own mouse still for a moment
	sent = now();
	return 0;
}

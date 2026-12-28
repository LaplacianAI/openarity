// mouse frame <pid>          the frames of its windows on the screen, from the top left
// mouse click <x> <y>        mouse drag <x> <y> <x2> <y2>
#import <AppKit/AppKit.h>
static void put(CGEventType t, CGPoint p) { CGEventRef e = CGEventCreateMouseEvent(NULL, t, p, kCGMouseButtonLeft); CGEventPost(kCGHIDEventTap, e); CFRelease(e); usleep(30000); }
int main(int n, char **v) { @autoreleasepool {
	if (!strcmp(v[1], "frame")) {
		for (NSDictionary *w in CFBridgingRelease(CGWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly, kCGNullWindowID))) {
			if ([w[(id)kCGWindowOwnerPID] intValue] != atoi(v[2])) continue;
			CGRect r; CGRectMakeWithDictionaryRepresentation((CFDictionaryRef)w[(id)kCGWindowBounds], &r);
			printf("%s %.0f %.0f %.0f %.0f\n", [w[(id)kCGWindowLayer] stringValue].UTF8String, r.origin.x, r.origin.y, r.size.width, r.size.height);
		}
		return 0;
	}
	if (!strcmp(v[1], "tap")) { // a key that shifts others, down and up: tap 61 is the right option key
		CGEventRef e = CGEventCreateKeyboardEvent(NULL, atoi(v[2]), true); CGEventSetFlags(e, kCGEventFlagMaskAlternate); CGEventPost(kCGHIDEventTap, e); CFRelease(e); usleep(90000);
		e = CGEventCreateKeyboardEvent(NULL, atoi(v[2]), false); CGEventSetFlags(e, 0); CGEventPost(kCGHIDEventTap, e); CFRelease(e); usleep(30000);
		return 0;
	}
	if (!strcmp(v[1], "key")) { // mouse key <code> [cmd]
		for (int down = 1; down >= 0; down--) {
			CGEventRef e = CGEventCreateKeyboardEvent(NULL, atoi(v[2]), down); CGEventSetFlags(e, n > 3 ? kCGEventFlagMaskCommand : 0); CGEventPost(kCGHIDEventTap, e); CFRelease(e); usleep(40000);
		}
		return 0;
	}
	if (!strcmp(v[1], "type")) {
		NSString *all = @(v[2]);
		for (NSUInteger i = 0; i < all.length; i++) for (int down = 1; down >= 0; down--) {
			unichar c = [all characterAtIndex:i]; CGEventRef e = CGEventCreateKeyboardEvent(NULL, 0, down); CGEventKeyboardSetUnicodeString(e, 1, &c); CGEventSetFlags(e, 0); CGEventPost(kCGHIDEventTap, e); CFRelease(e); usleep(12000);
		}
		return 0;
	}
	CGPoint a = {atof(v[2]), atof(v[3])};
	put(kCGEventMouseMoved, a); put(kCGEventLeftMouseDown, a);
	if (!strcmp(v[1], "drag")) {
		CGPoint b = {atof(v[4]), atof(v[5])};
		for (int i = 1; i <= 20; i++) put(kCGEventLeftMouseDragged, (CGPoint){a.x + (b.x - a.x) * i / 20, a.y + (b.y - a.y) * i / 20});
		a = b;
	}
	put(kCGEventLeftMouseUp, a);
}}

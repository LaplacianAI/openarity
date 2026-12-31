//go:build darwin

#import <AppKit/AppKit.h>
#import <ScreenCaptureKit/ScreenCaptureKit.h>
#include "see.h"

extern void seeFits(double wide, double high, int *w, int *h); // act.Fits
extern int seePick(CGRect *all, int n);

int see_allowed(void) { return CGPreflightScreenCaptureAccess(); }
void see_ask(void) { CGRequestScreenCaptureAccess(); }

enum { windowsMost = 64 };

// listed is the front window of a program in one of macOS's lists: it lists them from the front, and tells
// that much with no leave. Menus, tips and the like are in layers of their own.
static CGWindowID listed(CGWindowListOption which, int pid, CGRect *where, bool *bars) {
	CGRect rects[windowsMost];
	CGWindowID ids[windowsMost];
	int n = 0;
	NSArray *all = CFBridgingRelease(CGWindowListCopyWindowInfo(which | kCGWindowListExcludeDesktopElements, kCGNullWindowID));
	for (NSDictionary *w in all) {
		if ([w[(id)kCGWindowOwnerPID] intValue] != pid || [w[(id)kCGWindowLayer] intValue] != 0 || [w[(id)kCGWindowAlpha] doubleValue] == 0) continue;
		CGRect r;
		if (!CGRectMakeWithDictionaryRepresentation((CFDictionaryRef)w[(id)kCGWindowBounds], &r) || r.size.width < 40 || r.size.height < 40) continue;
		rects[n] = r;
		ids[n] = [w[(id)kCGWindowNumber] unsignedIntValue];
		if (++n == windowsMost) break;
	}
	int at = seePick(rects, n);
	if (at < 0) return 0;
	*where = rects[at];
	*bars = at > 0;
	return ids[at];
}

// front is the front window of a program. One that is in front may have none on the screen, as its window
// is on another space: then it is that one, and act looks whether it is the window that was read.
static CGWindowID front(int pid, CGRect *where, bool *bars) {
	CGWindowID id = listed(kCGWindowListOptionOnScreenOnly, pid, where, bars);
	return id ? id : listed(kCGWindowListOptionAll, pid, where, bars);
}

// What only shows something, as our own ring, lets the mouse through, and is passed over by macOS.
uint32_t see_whose(CGPoint at) {
	@autoreleasepool {
		NSPoint from = NSMakePoint(at.x, CGDisplayBounds(CGMainDisplayID()).size.height - at.y); // that call counts from below
		NSInteger number = [NSWindow windowNumberAtPoint:from belowWindowWithWindowNumber:0];
		return number > 0 ? (uint32_t)number : 0;
	}
}

static see_picture dots(CGImageRef image) {
	see_picture p = {0};
	p.wide = (int)CGImageGetWidth(image);
	p.high = (int)CGImageGetHeight(image);
	p.dots = calloc((size_t)p.wide * p.high, 4);
	CGColorSpaceRef colours = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
	CGContextRef into = CGBitmapContextCreate(p.dots, p.wide, p.high, 8, (size_t)p.wide * 4, colours, (CGBitmapInfo)kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
	CGContextSetRGBFillColor(into, 1, 1, 1, 1); // a round corner shows nothing of what is behind it
	CGContextFillRect(into, CGRectMake(0, 0, p.wide, p.high));
	CGContextDrawImage(into, CGRectMake(0, 0, p.wide, p.high), image);
	CGContextRelease(into);
	CGColorSpaceRelease(colours);
	return p;
}

// What macOS answers may come after nobody waits for it any more, so it is kept in here.
@interface Seen : NSObject {
@public
	see_picture picture;
	dispatch_semaphore_t over;
}
@end
@implementation Seen
- (void)dealloc { free(picture.dots); }
@end

see_picture see_window(int pid, double seconds) {
	@autoreleasepool {
		see_picture none = {0};
		CGRect where = CGRectZero;
		bool bars = false;
		CGWindowID id = front(pid, &where, &bars);
		if (!id) return none.error = see_no_window, none;
		if (!CGPreflightScreenCaptureAccess()) return none.error = see_no_leave, none;
		Seen *seen = [Seen new];
		seen->over = dispatch_semaphore_create(0);
		void (^fails)(NSError *) = ^(NSError *e) {
			seen->picture.error = e.code == SCStreamErrorUserDeclined ? see_no_leave : e ? (int)e.code : see_no_window;
			dispatch_semaphore_signal(seen->over);
		};
		[SCShareableContent getShareableContentExcludingDesktopWindows:YES onScreenWindowsOnly:NO completionHandler:^(SCShareableContent *all, NSError *e) {
			SCWindow *window = nil;
			for (SCWindow *w in all.windows)
				if (w.windowID == id) window = w;
			if (!window) return fails(e);
			SCContentFilter *alone = [[SCContentFilter alloc] initWithDesktopIndependentWindow:window];
			SCStreamConfiguration *how = [SCStreamConfiguration new];
			int w = 0, h = 0;
			seeFits(where.size.width * alone.pointPixelScale, where.size.height * alone.pointPixelScale, &w, &h);
			how.width = (size_t)w;
			how.height = (size_t)h;
			how.showsCursor = NO;
			how.ignoreShadowsSingleWindow = YES;
			how.scalesToFit = YES;
			if (@available(macOS 14.2, *)) how.includeChildWindows = NO; // or a dot of it is somewhere else in the window
			[SCScreenshotManager captureImageWithFilter:alone configuration:how completionHandler:^(CGImageRef image, NSError *e) {
				if (!image) return fails(e);
				seen->picture = dots(image);
				dispatch_semaphore_signal(seen->over);
			}];
		}];
		if (dispatch_semaphore_wait(seen->over, dispatch_time(DISPATCH_TIME_NOW, (int64_t)(seconds * NSEC_PER_SEC)))) return none.error = see_too_late, none;
		see_picture p = seen->picture;
		seen->picture.dots = NULL; // whoever asked frees it
		// It may have moved while it was taken: then the picture is of a place it is not at.
		CGRect now = CGRectZero;
		if (front(pid, &now, &bars) != id || !CGRectEqualToRect(now, where)) return free(p.dots), none.error = see_too_late, none;
		p.window = id;
		p.bars = bars;
		p.x = where.origin.x, p.y = where.origin.y, p.w = where.size.width, p.h = where.size.height;
		return p;
	}
}

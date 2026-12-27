// What does a press on a plain button of another program answer, and was it pressed?
#import <Cocoa/Cocoa.h>
#import <ApplicationServices/ApplicationServices.h>
#include <mach/mach_time.h>
static double ms(void) { static mach_timebase_info_data_t t; if (!t.denom) mach_timebase_info(&t); return mach_absolute_time() * 1.0 * t.numer / t.denom / 1e6; }
@interface T : NSObject @end
@implementation T - (void)hit:(NSButton *)s { printf("      pressed %s\n", s.title.UTF8String); fflush(stdout); } @end
static int serve(int seen, int key) {
	NSApplication *a = [NSApplication sharedApplication]; [a setActivationPolicy:seen ? NSApplicationActivationPolicyRegular : NSApplicationActivationPolicyAccessory];
	static T *t; t = [T new];
	NSWindow *w = [[NSWindow alloc] initWithContentRect:NSMakeRect(100, 100, 400, 300) styleMask:NSWindowStyleMaskTitled backing:NSBackingStoreBuffered defer:NO];
	NSArray *names = @[@"with title", @"plain frame", @"tick", @"no bezel"];
	for (int i = 0; i < 4; i++) {
		NSButton *b = i == 0 ? [NSButton buttonWithTitle:names[i] target:t action:@selector(hit:)] : i == 2 ? [NSButton checkboxWithTitle:names[i] target:t action:@selector(hit:)] : [[NSButton alloc] initWithFrame:NSZeroRect];
		b.title = names[i]; b.target = t; b.action = @selector(hit:); b.frame = NSMakeRect(10, 10 + 40 * i, 200, 30); if (i == 3) b.bordered = NO;
		[w.contentView addSubview:b];
	}
	if (!seen) w.alphaValue = 0;
	if (key) { [a activateIgnoringOtherApps:YES]; [w makeKeyAndOrderFront:nil]; } else [w orderBack:nil];
	dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 300 * NSEC_PER_MSEC), dispatch_get_main_queue(), ^{ for (NSButton *b in w.contentView.subviews) { BOOL ok = [b accessibilityPerformPress]; printf("   itself “%s”: %d\n", b.title.UTF8String, ok); } fflush(stdout); });
	dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 6 * NSEC_PER_SEC), dispatch_get_main_queue(), ^{ exit(0); });
	[a run]; return 0;
}
static void each(AXUIElementRef el) {
	CFTypeRef role = NULL, title = NULL, kids = NULL; AXUIElementCopyAttributeValue(el, kAXRoleAttribute, &role); AXUIElementCopyAttributeValue(el, kAXTitleAttribute, &title);
	if (role && (CFEqual(role, kAXButtonRole) || CFEqual(role, kAXCheckBoxRole)) && title && [(__bridge id)title length]) for (int i = 0; i < 2; i++) {
		double b = ms(); int e = AXUIElementPerformAction(el, kAXPressAction); printf("   press “%s”: %d after %.0f ms\n", [(__bridge id)title UTF8String], e, ms() - b); fflush(stdout); usleep(100000);
	}
	if (AXUIElementCopyAttributeValue(el, kAXChildrenAttribute, &kids) == 0 && kids) for (id k in (__bridge NSArray *)kids) each((__bridge AXUIElementRef)k);
}
int main(int n, char **v) { @autoreleasepool {
	if (n > 1 && !strcmp(v[1], "serve")) return serve(atoi(v[2]), atoi(v[3]));
	for (int how = 0; how < 3; how++) {
		int seen = how != 2, key = how == 0; printf("%s, %s\n", seen ? "seen" : "unseen", key ? "in front" : "behind"); fflush(stdout);
		NSTask *t = [NSTask new]; t.launchPath = @(v[0]); t.arguments = @[@"serve", seen ? @"1" : @"0", key ? @"1" : @"0"]; [t launch]; usleep(1200000);
		AXUIElementRef a = AXUIElementCreateApplication(t.processIdentifier); CFTypeRef w = NULL; AXUIElementCopyAttributeValue(a, kAXWindowsAttribute, &w);
		if (w && CFArrayGetCount(w)) each(CFArrayGetValueAtIndex(w, 0)); else printf("no window\n");
		[t terminate]; [t waitUntilExit];
	}
} }

//go:build darwin

#import <AppKit/AppKit.h>
#import <Carbon/Carbon.h>
#include "apps.h"

extern void handsFirst(uintptr_t what);
extern void handsOpened(uintptr_t what, int pid, char *why);

void apps_loop(void) {
	@autoreleasepool { (void)NSWorkspace.sharedWorkspace; } // it follows what is in front from here on
	CFRunLoopRun();
}

void apps_end(void) {
	dispatch_async(dispatch_get_main_queue(), ^{ CFRunLoopStop(CFRunLoopGetMain()); });
}

void apps_first(uintptr_t what) {
	dispatch_async(dispatch_get_main_queue(), ^{ @autoreleasepool { handsFirst(what); } });
}

static char *copy(NSString *s) { return s.length ? strdup(s.UTF8String) : NULL; }

static apps_app told(NSRunningApplication *a) {
	return (apps_app){a ? a.processIdentifier : 0, copy(a.localizedName), copy(a.bundleIdentifier), copy(a.bundleURL.path)};
}

// inside is an app that has a window for them to work in, from the front: this one, or the first
// that is in the Dock.
static NSRunningApplication *inside(NSRunningApplication *only) {
	NSArray *all = CFBridgingRelease(CGWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID));
	for (NSDictionary *w in all) {
		CGRect r;
		if ([w[(id)kCGWindowLayer] intValue] != 0 || [w[(id)kCGWindowAlpha] doubleValue] == 0) continue;
		if (!CGRectMakeWithDictionaryRepresentation((CFDictionaryRef)w[(id)kCGWindowBounds], &r) || r.size.width < 40 || r.size.height < 40) continue;
		pid_t pid = [w[(id)kCGWindowOwnerPID] intValue];
		if (only ? pid != only.processIdentifier : 0) continue;
		NSRunningApplication *a = only ?: [NSRunningApplication runningApplicationWithProcessIdentifier:pid];
		if (only || (a && a.activationPolicy == NSApplicationActivationPolicyRegular)) return a;
	}
	return nil;
}

// passing is that a helper which shows a note or an alert does not count: it is the app behind it,
// unless the helper has a window of its own.
apps_app apps_front(int passing) {
	@autoreleasepool {
		NSRunningApplication *a = NSWorkspace.sharedWorkspace.frontmostApplication;
		if (a && passing && a.activationPolicy != NSApplicationActivationPolicyRegular && !inside(a)) a = inside(nil) ?: a;
		return told(a);
	}
}

apps_app apps_of(int pid) { @autoreleasepool { return told([NSRunningApplication runningApplicationWithProcessIdentifier:pid]); } }

int apps_running(int *pids, int most) {
	@autoreleasepool {
		int n = 0;
		for (NSRunningApplication *a in NSWorkspace.sharedWorkspace.runningApplications)
			if (n < most && a.activationPolicy != NSApplicationActivationPolicyProhibited && !a.terminated) pids[n++] = a.processIdentifier;
		return n;
	}
}

static NSURL *anyAddress(void) { return [NSURL URLWithString:@"https://openarity.example/"]; }

int apps_browses(const char *path) {
	@autoreleasepool {
		NSString *is = [@(path) stringByResolvingSymlinksInPath];
		for (NSURL *u in [NSWorkspace.sharedWorkspace URLsForApplicationsToOpenURL:anyAddress()])
			if ([[u.path stringByResolvingSymlinksInPath] isEqualToString:is]) return 1;
		return 0;
	}
}

char *apps_browser(void) { @autoreleasepool { return copy([NSWorkspace.sharedWorkspace URLForApplicationToOpenURL:anyAddress()].path); } }

char *apps_name(const char *path) {
	@autoreleasepool {
		NSString *s = [NSFileManager.defaultManager displayNameAtPath:@(path)];
		return copy([s.pathExtension.lowercaseString isEqualToString:@"app"] ? s.stringByDeletingPathExtension : s);
	}
}

char *apps_id(const char *path) { @autoreleasepool { return copy([NSBundle bundleWithPath:@(path)].bundleIdentifier); } }

static void opened(uintptr_t what, NSRunningApplication *a, NSError *e) {
	char *why = e ? copy(e.localizedDescription) ?: strdup("macOS did not open it") : NULL;
	handsOpened(what, a ? a.processIdentifier : 0, why);
	free(why);
}

void apps_open(const char *path, uintptr_t what) {
	@autoreleasepool {
		NSWorkspaceOpenConfiguration *c = NSWorkspaceOpenConfiguration.configuration;
		[NSWorkspace.sharedWorkspace openApplicationAtURL:[NSURL fileURLWithPath:@(path)] configuration:c completionHandler:^(NSRunningApplication *a, NSError *e) { opened(what, a, e); }];
	}
}

void apps_browse(const char *address, const char *path, uintptr_t what) {
	@autoreleasepool {
		NSURL *u = [NSURL URLWithString:@(address)];
		if (!u) { opened(what, nil, [NSError errorWithDomain:NSURLErrorDomain code:NSURLErrorBadURL userInfo:@{NSLocalizedDescriptionKey: @"that is no web address"}]); return; }
		NSWorkspaceOpenConfiguration *c = NSWorkspaceOpenConfiguration.configuration;
		[NSWorkspace.sharedWorkspace openURLs:@[u] withApplicationAtURL:[NSURL fileURLWithPath:@(path)] configuration:c completionHandler:^(NSRunningApplication *a, NSError *e) { opened(what, a, e); }];
	}
}

// Shortcuts go by the keyboard's Latin letters, also where it writes others.
int apps_key(UniChar sign) {
	TISInputSourceRef board = TISCopyCurrentASCIICapableKeyboardLayoutInputSource();
	if (!board) return -1;
	CFDataRef data = TISGetInputSourceProperty(board, kTISPropertyUnicodeKeyLayoutData);
	int found = -1;
	for (int code = 0; data && code < 127 && found < 0; code++) {
		UInt32 dead = 0;
		UniChar out[4];
		UniCharCount n = 0;
		if (UCKeyTranslate((const UCKeyboardLayout *)CFDataGetBytePtr(data), code, kUCKeyActionDown, 0, LMGetKbdType(), kUCKeyTranslateNoDeadKeysMask, &dead, 4, &n, out) == noErr && n == 1 && out[0] == sign) found = code;
	}
	CFRelease(board);
	return found;
}

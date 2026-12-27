// A page that is one text to write in, as the message of a mail is: what does it tell, and how is text added to it?
#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>
#import <ApplicationServices/ApplicationServices.h>
#define NS(x) ((__bridge id)(x))
static CFTypeRef ask(AXUIElementRef el, CFStringRef a) { CFTypeRef v = NULL; AXUIElementCopyAttributeValue(el, a, &v); return v; }
static NSString *flat(CFTypeRef v) { NSString *s = v ? [[NS(v) description] stringByReplacingOccurrencesOfString:@"\n" withString:@"⏎"] : @"-"; return s.length > 160 ? [s substringToIndex:160] : s; }
static BOOL can(AXUIElementRef el, CFStringRef a) { Boolean y = 0; AXUIElementIsAttributeSettable(el, a, &y); return y; }
static AXUIElementRef page(AXUIElementRef el, int depth) { CFTypeRef r = ask(el, kAXRoleAttribute); if (r && CFEqual(r, CFSTR("AXWebArea"))) return (AXUIElementRef)CFRetain(el); CFTypeRef k = depth < 14 ? ask(el, kAXChildrenAttribute) : NULL; if (k) for (id x in (NSArray *)NS(k)) { AXUIElementRef p = page((__bridge AXUIElementRef)x, depth + 1); if (p) return p; } return NULL; }
static int serve(void) {
	NSApplication *a = [NSApplication sharedApplication]; [a setActivationPolicy:NSApplicationActivationPolicyRegular];
	NSWindow *w = [[NSWindow alloc] initWithContentRect:NSMakeRect(100, 100, 500, 400) styleMask:NSWindowStyleMaskTitled backing:NSBackingStoreBuffered defer:NO];
	WKWebView *v = [[WKWebView alloc] initWithFrame:NSMakeRect(0, 0, 500, 400)]; w.contentView = v; [w makeFirstResponder:v];
	[v loadHTMLString:@"<body contenteditable><div><br></div><div>-- <br>Sam, <b>Shop</b></div><blockquote type=cite>On Friday Priya wrote:<br>Does <i>Friday</i> still work?</blockquote><script>onload=()=>{document.body.focus();getSelection().collapse(document.body.firstChild,0)}</script></body>" baseURL:nil];
	[a activateIgnoringOtherApps:YES]; [w makeKeyAndOrderFront:nil];
	dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 5 * NSEC_PER_SEC), dispatch_get_main_queue(), ^{ [NSTimer scheduledTimerWithTimeInterval:1.5 repeats:YES block:^(NSTimer *t) { [v evaluateJavaScript:@"document.body.innerHTML.split('<script')[0]" completionHandler:^(id r, NSError *e) { printf("      it is %s\n", [[r description] stringByReplacingOccurrencesOfString:@"\n" withString:@"⏎"].UTF8String); fflush(stdout); }]; }]; });
	dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 14 * NSEC_PER_SEC), dispatch_get_main_queue(), ^{ exit(0); });
	[a run]; return 0;
}
int main(int n, char **v) { @autoreleasepool {
	setvbuf(stdout, NULL, _IONBF, 0); if (n > 1) return serve();
	NSTask *t = [NSTask new]; t.launchPath = @(v[0]); t.arguments = @[@"serve"]; [t launch]; usleep(3500000);
	AXUIElementRef a = AXUIElementCreateApplication(t.processIdentifier); CFTypeRef w = ask(a, kAXFocusedWindowAttribute); AXUIElementRef p = w ? page(w, 0) : NULL; if (!p) { printf("no page\n"); return 1; }
	CFTypeRef f = ask(a, kAXFocusedUIElementAttribute); printf("  the cursor is in %s, which is the page: %d\n", flat(ask(f, kAXRoleAttribute)).UTF8String, f && CFEqual(f, p));
	CFArrayRef names = NULL; AXUIElementCopyAttributeNames(p, &names); for (id x in (NSArray *)NS(names)) if ([@"AXValue AXSelectedText AXSelectedTextRange AXNumberOfCharacters AXEditableAncestor AXHighestEditableAncestor AXInsertionPointLineNumber AXDescription AXTitle AXSubrole AXRoleDescription AXFocused" containsString:x]) printf("  %s = “%s” settable %d\n", [x UTF8String], flat(ask(p, (__bridge CFStringRef)x)).UTF8String, can(p, (__bridge CFStringRef)x));
	int e = AXUIElementSetAttributeValue(p, kAXSelectedTextAttribute, CFSTR("Friday works.\nSee you.")); usleep(500000); printf("  selected text at the cursor: %d\n", e); usleep(1500000);
	e = AXUIElementSetAttributeValue(p, kAXFocusedAttribute, kCFBooleanTrue); printf("  focus %d\n", e);
	UniChar b[32]; NSString *s = @"typed here"; [s getCharacters:b]; for (int down = 1; down >= 0; down--) { CGEventRef k = CGEventCreateKeyboardEvent(NULL, 0, down); CGEventKeyboardSetUnicodeString(k, s.length, b); CGEventSetFlags(k, 0); CGEventPostToPid(t.processIdentifier, k); } printf("  typed\n"); usleep(2000000);
	for (int down = 1; down >= 0; down--) { CGEventRef k = CGEventCreateKeyboardEvent(NULL, 36, down); CGEventSetFlags(k, kCGEventFlagMaskShift); CGEventPostToPid(t.processIdentifier, k); } printf("  shift+return\n"); usleep(2000000);
	[t terminate];
} }

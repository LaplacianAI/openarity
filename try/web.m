// How is text added in a box of a web page, by its name?
#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>
#import <ApplicationServices/ApplicationServices.h>
#define NS(x) ((__bridge id)(x))
@interface T : NSObject <WKScriptMessageHandler> @end
@implementation T - (void)userContentController:(WKUserContentController *)c didReceiveScriptMessage:(WKScriptMessage *)m { printf("      page: %s\n", [[m.body description] stringByReplacingOccurrencesOfString:@"\n" withString:@"⏎"].UTF8String); fflush(stdout); } @end
static int serve(void) {
	NSApplication *a = [NSApplication sharedApplication]; [a setActivationPolicy:NSApplicationActivationPolicyRegular];
	NSWindow *w = [[NSWindow alloc] initWithContentRect:NSMakeRect(100, 100, 500, 400) styleMask:NSWindowStyleMaskTitled backing:NSBackingStoreBuffered defer:NO];
	WKWebViewConfiguration *c = [WKWebViewConfiguration new]; [c.userContentController addScriptMessageHandler:[T new] name:@"did"];
	WKWebView *v = [[WKWebView alloc] initWithFrame:NSMakeRect(0, 0, 500, 400) configuration:c]; w.contentView = v;
	[v loadHTMLString:@"<script>const say=(n,e)=>webkit.messageHandlers.did.postMessage(n+' '+e.type+' '+(e.inputType||'')+' “'+(e.target.value??e.target.innerText)+'”')</script><input id=a aria-label=line value='one' oninput=\"say('line',event)\"><br><textarea aria-label=area oninput=\"say('area',event)\">Dear Priya,</textarea><div contenteditable aria-label=rich role=textbox aria-multiline=true oninput=\"say('rich',event)\" style='border:1px solid;min-height:60px'>Dear <b>Priya</b>,</div>" baseURL:[NSURL URLWithString:@"https://x.example/"]];
	[a activateIgnoringOtherApps:YES]; [w makeKeyAndOrderFront:nil];
	dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 25 * NSEC_PER_SEC), dispatch_get_main_queue(), ^{ exit(0); });
	[a run]; return 0;
}
static CFTypeRef ask(AXUIElementRef el, CFStringRef a) { CFTypeRef v = NULL; AXUIElementCopyAttributeValue(el, a, &v); return v; }
static NSString *flat(CFTypeRef v) { return v ? [[NS(v) description] stringByReplacingOccurrencesOfString:@"\n" withString:@"⏎"] : @"-"; }
static BOOL can(AXUIElementRef el, CFStringRef a) { Boolean y = 0; AXUIElementIsAttributeSettable(el, a, &y); return y; }
static void range(AXUIElementRef el, CFIndex from, CFIndex n) { CFRange r = {from, n}, is = {-1, -1}; AXValueRef v = AXValueCreate(kAXValueTypeCFRange, &r); int e = AXUIElementSetAttributeValue(el, kAXSelectedTextRangeAttribute, v); usleep(60000); CFTypeRef b = ask(el, kAXSelectedTextRangeAttribute); if (b) AXValueGetValue(b, kAXValueTypeCFRange, &is); printf("    mark %ld,%ld: %d, now %ld,%ld\n", from, n, e, is.location, is.length); }
static void find(AXUIElementRef el, int depth, NSMutableArray *out) {
	CFTypeRef r = ask(el, kAXRoleAttribute); if (r && (CFEqual(r, kAXTextFieldRole) || CFEqual(r, kAXTextAreaRole))) [out addObject:NS(el)];
	CFTypeRef k = depth < 14 ? ask(el, kAXChildrenAttribute) : NULL; if (k) for (id x in (NSArray *)NS(k)) find((__bridge AXUIElementRef)x, depth + 1, out);
}
int main(int n, char **v) { @autoreleasepool {
	setvbuf(stdout, NULL, _IONBF, 0);
	if (n > 1) return serve();
	NSTask *t = [NSTask new]; t.launchPath = @(v[0]); t.arguments = @[@"serve"]; [t launch]; usleep(3500000);
	AXUIElementRef a = AXUIElementCreateApplication(t.processIdentifier); NSMutableArray *all = [NSMutableArray new]; CFTypeRef ws = ask(a, kAXWindowsAttribute);
	if (ws) find(CFArrayGetValueAtIndex(ws, 0), 0, all);
	for (id x in all) { AXUIElementRef el = (__bridge AXUIElementRef)x;
		CFTypeRef d = ask(el, kAXDescriptionAttribute), ti = ask(el, kAXTitleAttribute); printf("\n%s/%s %s “%s”\n", [NS(ask(el, kAXRoleAttribute)) UTF8String], flat(ask(el, kAXSubroleAttribute)).UTF8String, flat(d ?: ti).UTF8String, flat(ask(el, kAXValueAttribute)).UTF8String);
		CFArrayRef p = NULL; AXUIElementCopyParameterizedAttributeNames(el, &p); printf("  takes %s\n", p ? [[(NSArray *)NS(p) componentsJoinedByString:@" "] UTF8String] : "-");
		printf("  settable: value %d range %d text %d focus %d\n", can(el, kAXValueAttribute), can(el, kAXSelectedTextRangeAttribute), can(el, kAXSelectedTextAttribute), can(el, kAXFocusedAttribute));
		AXUIElementSetAttributeValue(el, kAXFocusedAttribute, kCFBooleanTrue); usleep(100000);
		CFIndex len = 0; CFTypeRef nn = ask(el, kAXNumberOfCharactersAttribute); if (nn) CFNumberGetValue(nn, kCFNumberCFIndexType, &len);
		range(el, len, 0); int e = AXUIElementSetAttributeValue(el, kAXSelectedTextAttribute, CFSTR("\nFirst way.")); usleep(400000); printf("  selected text: %d, holds “%s”\n", e, flat(ask(el, kAXValueAttribute)).UTF8String);
		nn = ask(el, kAXNumberOfCharactersAttribute); if (nn) CFNumberGetValue(nn, kCFNumberCFIndexType, &len);
		CFRange r = {len, 0}; AXValueRef rv = AXValueCreate(kAXValueTypeCFRange, &r); CFTypeRef got = NULL; e = AXUIElementCopyParameterizedAttributeValue(el, CFSTR("AXReplaceRangeWithText"), (__bridge CFTypeRef)@[NS(rv), @"\nSecond way."], &got); usleep(400000); printf("  replace range: %d gives %s, holds “%s”\n", e, flat(got).UTF8String, flat(ask(el, kAXValueAttribute)).UTF8String);
		NSString *was = flat(ask(el, kAXValueAttribute)); e = AXUIElementSetAttributeValue(el, kAXValueAttribute, (__bridge CFStringRef)[[(NSString *)NS(ask(el, kAXValueAttribute)) description] stringByAppendingString:@"\nThird way."]); usleep(400000); printf("  value: %d, holds “%s” (was “%s”)\n", e, flat(ask(el, kAXValueAttribute)).UTF8String, was.UTF8String);
	}
	[t terminate];
} }

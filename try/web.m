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
static CFTypeRef param(AXUIElementRef el, CFStringRef a, CFTypeRef p, int *e) { CFTypeRef v = NULL; int x = AXUIElementCopyParameterizedAttributeValue(el, a, p, &v); if (e) *e = x; return v; }
static void operate(AXUIElementRef el, AXUIElementRef page, int whole, NSString *add) {
	int e = 0; CFTypeRef r = param(el, CFSTR("AXTextMarkerRangeForUIElement"), el, &e); if (!r) r = param(page, CFSTR("AXTextMarkerRangeForUIElement"), el, &e);
	if (!r) { printf("  no range of it: %d\n", e); return; }
	CFTypeRef end = param(page, CFSTR("AXEndTextMarkerForTextMarkerRange"), r, &e), prev = end ? param(page, CFSTR("AXPreviousTextMarkerForTextMarker"), end, &e) : NULL;
	if (!end || !prev) { printf("  no end of it: %d\n", e); return; }
	CFTypeRef last = param(page, CFSTR("AXTextMarkerRangeForUnorderedTextMarkers"), (__bridge CFTypeRef)@[NS(whole ? prev : end), NS(end)], &e);
	CFTypeRef s = last ? param(page, CFSTR("AXStringForTextMarkerRange"), last, &e) : NULL; if (!last) { printf("  no last sign: %d\n", e); return; }
	NSString *text = whole ? [(s ? (NSString *)NS(s) : @"") stringByAppendingString:add] : add;
	NSDictionary *op = @{@"AXTextOperationType": @"TextOperationReplace", @"AXTextOperationMarkerRanges": @[NS(last)], @"AXTextOperationReplacementString": text, @"AXTextOperationSmartReplace": @NO};
	CFTypeRef got = param(page, CFSTR("AXTextOperation"), (__bridge CFTypeRef)op, &e); usleep(400000);
	printf("  operation on %s: %d gives %s, holds “%s”\n", whole ? "the last sign" : "its end", e, flat(got).UTF8String, flat(ask(el, kAXValueAttribute)).UTF8String);
}
static AXUIElementRef pageOf(AXUIElementRef el) { for (CFTypeRef p = CFRetain(el); p; p = ask(p, kAXParentAttribute)) { CFTypeRef r = ask(p, kAXRoleAttribute); if (r && CFEqual(r, CFSTR("AXWebArea"))) return p; } return NULL; }
static void trial(int pid) {
	AXUIElementRef a = AXUIElementCreateApplication(pid); AXUIElementSetAttributeValue(a, CFSTR("AXManualAccessibility"), kCFBooleanTrue); AXUIElementSetAttributeValue(a, CFSTR("AXEnhancedUserInterface"), kCFBooleanTrue);
	NSMutableArray *all = [NSMutableArray new]; for (int i = 0; i < 40 && all.count < 3; i++) { [all removeAllObjects]; CFTypeRef w = ask(a, kAXFocusedWindowAttribute); if (!w) { CFTypeRef ws = ask(a, kAXWindowsAttribute); if (ws && CFArrayGetCount(ws)) w = CFArrayGetValueAtIndex(ws, 0); } if (w) find(w, 0, all); usleep(250000); }
	printf("%lu boxes\n", all.count);
	for (id x in all) { AXUIElementRef el = (__bridge AXUIElementRef)x, page = pageOf(el); if (!page) continue;
		CFTypeRef d = ask(el, kAXDescriptionAttribute), ti = ask(el, kAXTitleAttribute); printf("\n%s “%s” “%s”\n", [NS(ask(el, kAXRoleAttribute)) UTF8String], flat(d ?: ti).UTF8String, flat(ask(el, kAXValueAttribute)).UTF8String);
		CFArrayRef pn = NULL; AXUIElementCopyParameterizedAttributeNames(page, &pn); printf("  the page takes operations: %d\n", pn && [(NSArray *)NS(pn) containsObject:@"AXTextOperation"]);
		AXUIElementSetAttributeValue(el, kAXFocusedAttribute, kCFBooleanTrue); usleep(150000);
		CFIndex len = 0; CFTypeRef nn = ask(el, kAXNumberOfCharactersAttribute); if (nn) CFNumberGetValue(nn, kCFNumberCFIndexType, &len);
		range(el, len, 0); int e = AXUIElementSetAttributeValue(el, kAXSelectedTextAttribute, CFSTR("\nFirst way.")); usleep(400000); printf("  selected text: %d, holds “%s”\n", e, flat(ask(el, kAXValueAttribute)).UTF8String);
		operate(el, page, 0, @"\nSecond way."); operate(el, page, 1, @"\nThird way.");
		CFTypeRef kids = ask(el, kAXChildrenAttribute); printf("  in it are %ld things: ", kids ? CFArrayGetCount(kids) : -1); if (kids) for (id k in (NSArray *)NS(kids)) printf("[%s “%s”] ", flat(ask((__bridge AXUIElementRef)k, kAXRoleAttribute)).UTF8String, flat(ask((__bridge AXUIElementRef)k, kAXValueAttribute)).UTF8String); printf("\n");
		e = AXUIElementSetAttributeValue(el, kAXValueAttribute, CFSTR("All new.\nTwo lines.")); usleep(400000); printf("  value: %d, holds “%s”\n", e, flat(ask(el, kAXValueAttribute)).UTF8String);
	}
}
int main(int n, char **v) { @autoreleasepool {
	setvbuf(stdout, NULL, _IONBF, 0);
	if (n > 1 && !strcmp(v[1], "serve")) return serve();
	if (n > 1) { printf("== process %s\n", v[1]); trial(atoi(v[1])); return 0; }
	NSTask *t = [NSTask new]; t.launchPath = @(v[0]); t.arguments = @[@"serve"]; [t launch]; usleep(3000000);
	printf("== WebKit\n"); trial(t.processIdentifier); [t terminate];
} }

//go:build darwin

#import <AppKit/AppKit.h>
#import <WebKit/WebKit.h>
#include <malloc/malloc.h>
#include "window.h"

extern void windowFirst(uintptr_t what);
extern void windowDid(int what, int item, char *text);

// A sign that ends a text in C comes as ␀.
static NSString *str(const char *s) { return s ? [@(s) stringByReplacingOccurrencesOfString:@"␀" withString:@"\0"] : @""; }

// Thing is an item, and the control it is drawn as.
@interface Thing : NSObject
@property NSString *kind, *name, *value, *hint, *html;
@property NSInteger at, parent;
@property int state;
@property BOOL enabled;
@property NSMutableArray<Thing *> *inside;
@end
@implementation Thing @end

@interface Down : NSView @end // counts from its top, as a page does
@implementation Down
- (BOOL)isFlipped { return YES; }
@end

@interface Cell : Down // knows how to open what it stands for, as those of the Finder do
@property (copy) void (^open)(void);
@property NSArray<NSString *> *kinds;
@end
@implementation Cell
- (BOOL)isAccessibilityElement { return YES; }
- (NSAccessibilityRole)accessibilityRole { return NSAccessibilityCellRole; }
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-implementations"
- (NSArray *)accessibilityActionNames { return @[@"AXOpen"]; }
- (NSString *)accessibilityActionDescription:(NSAccessibilityActionName)action { return @"open"; }
- (void)accessibilityPerformAction:(NSAccessibilityActionName)action { if ([action isEqual:@"AXOpen"]) self.open(); }
#pragma clang diagnostic pop
@end

// Bare is a control that offers nothing by its name, as some apps draw their own.
// A button takes a click, and a box takes keys.
@interface Bare : NSView
@property NSMutableString *text;
@property BOOL writes, lost; // where it is lost, only its window is known to be there
@end

// Canvas is a drawing: a square on white, in the colour its text says. It tells nothing of what is on
// it, and of the mouse what was done and where, counted from its top left.
@interface Canvas : NSView
@property NSString *colour;
@end

@interface Desk : NSObject <NSTableViewDataSource, NSTableViewDelegate, NSTextFieldDelegate, NSTextViewDelegate, WKScriptMessageHandler>
@property NSWindow *window, *sheet;
@property NSMutableArray<NSWindow *> *closed;                 // kept, as many an app does
@property NSMutableDictionary<NSString *, NSView *> *views;    // by what they are drawn for
@property NSMapTable<NSView *, Thing *> *drawn;               // what each control shows now
@property NSMapTable<NSView *, NSArray<Thing *> *> *lists;    // the rows of each table
@property BOOL seen, drawing;
@end

static Desk *desk;

static void did(int what, Thing *t, NSString *text) {
	if (t && !desk.drawing) windowDid(what, (int)t.at, (char *)(text ?: @"").UTF8String);
}

@implementation Bare
- (BOOL)isAccessibilityElement { return YES; }
- (NSAccessibilityRole)accessibilityRole { return self.writes ? NSAccessibilityTextAreaRole : NSAccessibilityButtonRole; }
- (id)accessibilityValue { return self.writes ? [self.text copy] : nil; }
- (BOOL)isAccessibilitySelectorAllowed:(SEL)s { // no press, and nothing that is set but the cursor
	return s != @selector(accessibilityPerformPress) && s != @selector(setAccessibilityValue:) && s != @selector(setAccessibilitySelectedText:) && s != @selector(setAccessibilitySelectedTextRange:) && [super isAccessibilitySelectorAllowed:s];
}
- (id)accessibilityHitTest:(NSPoint)p { return self.lost ? self.window : [super accessibilityHitTest:p]; }
- (BOOL)isAccessibilityFocused { return self.window.firstResponder == self; }
- (void)setAccessibilityFocused:(BOOL)on { if (on) [self.window makeFirstResponder:self]; }
- (BOOL)acceptsFirstResponder { return self.writes; }
- (BOOL)acceptsFirstMouse:(NSEvent *)e { return YES; }
- (void)drawRect:(NSRect)r { [NSColor.systemTealColor setFill]; NSRectFill(r); }
- (void)mouseDown:(NSEvent *)e { if (!self.writes) did(WINDOW_PRESSED, [desk.drawn objectForKey:self], nil); }
- (void)keyDown:(NSEvent *)e {
	if (!self.writes || e.modifierFlags & NSEventModifierFlagCommand) return;
	if (e.keyCode == 36) { did(WINDOW_ENTERED, [desk.drawn objectForKey:self], nil); return; }
	[self.text appendString:e.characters];
	did(WINDOW_WROTE, [desk.drawn objectForKey:self], self.text);
}
@end

@implementation Canvas {
	NSPoint from;
	BOOL dragged;
}
- (BOOL)isFlipped { return YES; }
- (BOOL)isAccessibilityElement { return NO; }
- (BOOL)acceptsFirstMouse:(NSEvent *)e { return YES; }
- (void)drawRect:(NSRect)r {
	[NSColor.whiteColor setFill];
	NSRectFill(self.bounds);
	[[self.colour isEqual:@"blue"] ? NSColor.blueColor : NSColor.redColor setFill];
	NSRectFill(NSMakeRect(300, 200, 40, 40));
}
- (NSPoint)at:(NSEvent *)e { return [self convertPoint:e.locationInWindow fromView:nil]; }
- (void)tell:(NSString *)what { did(WINDOW_WROTE, [desk.drawn objectForKey:self], what); }
- (void)mouseDown:(NSEvent *)e { from = [self at:e]; dragged = NO; }
- (void)mouseDragged:(NSEvent *)e { dragged = YES; }
- (void)mouseUp:(NSEvent *)e {
	NSPoint p = [self at:e];
	[self tell:dragged ? [NSString stringWithFormat:@"drag %.0f,%.0f %.0f,%.0f", from.x, from.y, p.x, p.y] : [NSString stringWithFormat:@"click %ld %.0f,%.0f", (long)e.clickCount, p.x, p.y]];
}
- (void)rightMouseDown:(NSEvent *)e { NSPoint p = [self at:e]; [self tell:[NSString stringWithFormat:@"right %.0f,%.0f", p.x, p.y]]; }
- (void)scrollWheel:(NSEvent *)e { if (e.scrollingDeltaY != 0) [self tell:e.scrollingDeltaY > 0 ? @"up" : @"down"]; }
- (void)updateTrackingAreas {
	for (NSTrackingArea *a in self.trackingAreas) [self removeTrackingArea:a];
	[self addTrackingArea:[[NSTrackingArea alloc] initWithRect:NSMakeRect(300, 200, 40, 40) options:NSTrackingMouseEnteredAndExited | NSTrackingActiveAlways owner:self userInfo:nil]];
	[super updateTrackingAreas];
}
- (void)mouseEntered:(NSEvent *)e { [self tell:@"over"]; }
@end

@implementation Desk

- (void)userContentController:(WKUserContentController *)c didReceiveScriptMessage:(WKScriptMessage *)m { // what, which, text
	if (!self.drawing) windowDid([m.body[0] intValue], [m.body[1] intValue], (char *)[m.body[2] description].UTF8String);
}
- (void)pressed:(NSView *)sender { did(WINDOW_PRESSED, [self.drawn objectForKey:sender], nil); }
- (void)entered:(NSTextField *)sender { did(WINDOW_ENTERED, [self.drawn objectForKey:sender], nil); }
- (void)chose:(NSMenuItem *)sender { windowDid(WINDOW_CHOSE, (int)sender.tag, ""); }
- (void)opened:(NSTableView *)sender { if (sender.clickedRow >= 0) did(WINDOW_OPENED, [self.lists objectForKey:sender][sender.clickedRow], nil); }
- (void)controlTextDidChange:(NSNotification *)n { did(WINDOW_WROTE, [self.drawn objectForKey:n.object], [n.object stringValue]); }
- (void)textDidChange:(NSNotification *)n { did(WINDOW_WROTE, [self.drawn objectForKey:n.object], [n.object string]); }
- (void)tableViewSelectionDidChange:(NSNotification *)n {
	NSTableView *t = n.object;
	if (t.selectedRow >= 0) did(WINDOW_PRESSED, [self.lists objectForKey:t][t.selectedRow], nil);
}
- (NSInteger)numberOfRowsInTableView:(NSTableView *)t { return [self.lists objectForKey:t].count; }
- (NSView *)tableView:(NSTableView *)t viewForTableColumn:(NSTableColumn *)c row:(NSInteger)r {
	Cell *cell = [[Cell alloc] initWithFrame:NSMakeRect(0, 0, 500, 22)];
	[self row:[self.lists objectForKey:t][r] in:cell];
	return cell;
}

// row puts one in a cell, which may have shown another until now.
- (void)row:(Thing *)row in:(Cell *)cell {
	cell.open = ^{ did(WINDOW_OPENED, row, nil); };
	NSArray<NSString *> *kinds = [row.inside valueForKey:@"kind"];
	if (![cell.kinds isEqual:kinds]) {
		cell.subviews = @[];
		for (Thing *in in row.inside) [cell addSubview:[self make:in]];
		cell.kinds = kinds;
	}
	for (NSUInteger i = 0; i < kinds.count; i++) {
		[self fill:cell.subviews[i] with:row.inside[i]];
		cell.subviews[i].frame = NSMakeRect(152 * i, 0, 150, 22);
	}
}

- (NSView *)make:(Thing *)t {
	NSString *k = t.kind;
	if ([t.hint isEqual:@"canvas"]) return [[Canvas alloc] initWithFrame:NSMakeRect(0, 0, 520, 420)];
	if ([t.hint hasPrefix:@"bare"]) {
		Bare *b = [Bare new];
		b.lost = [t.hint isEqual:@"bare, lost"];
		b.writes = ![k isEqual:@"button"];
		b.text = [t.value mutableCopy];
		return b;
	}
	if ([k isEqual:@"page"]) {
		WKWebViewConfiguration *c = [WKWebViewConfiguration new];
		[c.userContentController addScriptMessageHandler:self name:@"did"];
		return [[WKWebView alloc] initWithFrame:NSMakeRect(0, 0, 500, 420) configuration:c];
	}
	if ([k isEqual:@"button"]) return [NSButton buttonWithTitle:@"" target:self action:@selector(pressed:)];
	if ([k isEqual:@"checkbox"]) return [NSButton checkboxWithTitle:@"" target:self action:@selector(pressed:)];
	if ([k isEqual:@"choice"]) return [NSButton radioButtonWithTitle:@"" target:self action:@selector(pressed:)];
	if ([k isEqual:@"link"]) {
		NSButton *b = [NSButton buttonWithTitle:@"" target:self action:@selector(pressed:)];
		b.accessibilityRole = NSAccessibilityLinkRole;
		return b;
	}
	if ([k isEqual:@"text field"] || [k isEqual:@"search field"] || [k isEqual:@"password field"]) {
		Class c = [k isEqual:@"search field"] ? NSSearchField.class : [k isEqual:@"password field"] ? NSSecureTextField.class
			: [t.name isEqual:@"To:"] ? NSTokenField.class : NSTextField.class; // in a mail each name is a thing of its own
		NSTextField *f = [[c alloc] initWithFrame:NSZeroRect];
		f.delegate = self;
		f.target = self;
		f.action = @selector(entered:);
		[f.cell setSendsActionOnEndEditing:NO]; // only a press of Return is one
		if ([f isKindOfClass:NSSearchField.class]) ((NSSearchField *)f).sendsWholeSearchString = YES;
		return f;
	}
	if ([k isEqual:@"document"]) {
		NSScrollView *s = [[NSScrollView alloc] initWithFrame:NSMakeRect(0, 0, 500, 70)];
		NSTextView *d = [[NSTextView alloc] initWithFrame:s.bounds];
		d.delegate = self;
		s.hasVerticalScroller = YES;
		s.documentView = d;
		return s;
	}
	if ([k isEqual:@"row"]) { // a list, for all the rows that follow each other
		NSScrollView *s = [[NSScrollView alloc] initWithFrame:NSMakeRect(0, 0, 500, 130)];
		NSTableView *l = [[NSTableView alloc] initWithFrame:s.bounds];
		[l addTableColumn:[[NSTableColumn alloc] initWithIdentifier:@"all"]];
		l.tableColumns[0].width = 480;
		l.headerView = nil;
		l.rowHeight = 22;
		l.delegate = self;
		l.dataSource = self;
		l.target = self;
		l.doubleAction = @selector(opened:);
		s.hasVerticalScroller = YES;
		s.documentView = l;
		return s;
	}
	if ([k isEqual:@"group"]) {
		Down *g = [[Down alloc] initWithFrame:NSZeroRect];
		g.accessibilityElement = YES;
		g.accessibilityRole = NSAccessibilityGroupRole;
		return g;
	}
	NSTextField *l = [NSTextField labelWithString:@""];
	if ([k isEqual:@"heading"]) l.accessibilityRole = @"AXHeading";
	if ([k isEqual:@"image"]) l.accessibilityRole = NSAccessibilityImageRole;
	return l;
}

- (void)fill:(NSView *)v with:(Thing *)t {
	if ([v isKindOfClass:NSScrollView.class]) v = ((NSScrollView *)v).documentView;
	Thing *was = [self.drawn objectForKey:v];
	[self.drawn setObject:t forKey:v];
	if ([v isKindOfClass:WKWebView.class]) {
		WKWebView *page = (WKWebView *)v;
		if (![was.html isEqual:t.html]) [page loadHTMLString:t.html baseURL:[NSURL URLWithString:t.value]];
		NSMutableArray *holds = [NSMutableArray new];
		for (Thing *in in t.inside) [holds addObject:@[@(in.at), in.value]];
		NSString *all = [[NSString alloc] initWithData:[NSJSONSerialization dataWithJSONObject:holds options:0 error:nil] encoding:NSUTF8StringEncoding];
		if ([was.html isEqual:t.html]) [page evaluateJavaScript:[NSString stringWithFormat:@"hold(%@)", all] completionHandler:nil];
	} else if ([v isKindOfClass:Canvas.class]) {
		((Canvas *)v).colour = t.value;
		v.needsDisplay = YES;
	} else if ([v isKindOfClass:Bare.class]) {
		v.accessibilityLabel = t.name;
		((Bare *)v).text = [t.value mutableCopy];
	} else if ([v isKindOfClass:NSButton.class]) {
		NSButton *b = (NSButton *)v;
		b.title = t.name;
		b.toolTip = t.hint.length ? t.hint : nil;
		b.state = t.state == 2 ? NSControlStateValueOn : NSControlStateValueOff;
		b.enabled = t.enabled;
	} else if ([v isKindOfClass:NSTextView.class]) {
		NSTextView *d = (NSTextView *)v;
		if (![d.string isEqual:t.value]) d.string = t.value;
		d.accessibilityLabel = t.name;
	} else if ([v isKindOfClass:NSTextField.class]) {
		NSTextField *f = (NSTextField *)v;
		NSString *says = t.value.length || f.editable ? t.value : t.name;
		if ([v isKindOfClass:NSTokenField.class]) {
			NSArray *names = says.length ? [says componentsSeparatedByString:@", "] : @[];
			if (![[f.stringValue componentsSeparatedByString:@","] isEqual:names]) f.objectValue = names;
		} else if (![f.stringValue isEqual:says]) f.stringValue = says;
		if (f.editable) { f.placeholderString = t.hint; f.enabled = t.enabled; }
		if ([t.hint isEqual:@"secret"]) f.accessibilitySubrole = NSAccessibilitySecureTextFieldSubrole; // as a page does that hides what was shown
		if (f.editable || [t.kind isEqual:@"image"]) f.accessibilityLabel = t.name;
	} else if (![v isKindOfClass:NSTableView.class]) v.accessibilityLabel = t.name;
}

// draw puts things under each other in a view, and gives the height of all. A
// control that was there stays the same one.
- (CGFloat)draw:(NSArray<Thing *> *)things in:(NSView *)box as:(NSString *)path used:(NSMutableSet<NSString *> *)used {
	CGFloat y = 4;
	NSMutableDictionary<NSString *, NSNumber *> *nth = [NSMutableDictionary new];
	for (NSUInteger i = 0; i < things.count; i++) {
		Thing *t = things[i];
		NSMutableArray<Thing *> *rows = nil;
		if ([t.kind isEqual:@"row"]) {
			rows = [NSMutableArray arrayWithObject:t];
			while (i + 1 < things.count && [things[i + 1].kind isEqual:@"row"]) [rows addObject:things[++i]];
		}
		// A button is whatever stands in its place now, as in a list that uses its buttons again.
		NSString *is = [NSString stringWithFormat:@"%@/%@ %@", path, t.kind, rows || [t.kind isEqual:@"button"] ? @"" : t.name];
		nth[is] = @(nth[is].intValue + 1);
		is = [NSString stringWithFormat:@"%@ %@", is, nth[is]];
		[used addObject:is];
		NSView *v = self.views[is];
		if (!v) [box addSubview:self.views[is] = v = [self make:t]];
		[self fill:v with:t];
		if ([t.hint isEqual:@"bare, hidden"]) { v.frame = NSMakeRect(-400, 8, 0, 0); continue; } // where nobody sees it
		CGFloat high = [v isKindOfClass:NSScrollView.class] || [v isKindOfClass:WKWebView.class] || [v isKindOfClass:Canvas.class] ? v.frame.size.height : 24;
		if (rows) [self list:((NSScrollView *)v).documentView of:rows];
		if ([t.kind isEqual:@"group"]) high = [self draw:t.inside in:v as:is used:used];
		v.frame = NSMakeRect(8, y, 520, high);
		y += high + 4;
	}
	return y;
}

- (void)list:(NSTableView *)l of:(NSArray<Thing *> *)rows {
	NSString *(^says)(NSArray<Thing *> *) = ^(NSArray<Thing *> *all) {
		NSMutableString *s = [NSMutableString new];
		for (Thing *r in all) { for (Thing *in in r.inside) [s appendFormat:@"%@|%@|%@|", in.kind, in.name, in.value]; [s appendString:@"\n"]; }
		return s;
	};
	BOOL same = [says([self.lists objectForKey:l] ?: @[]) isEqual:says(rows)];
	[self.lists setObject:rows forKey:l];
	if (same) return;
	NSInteger was = l.selectedRow;
	if (l.numberOfRows == (NSInteger)rows.count) { // those that show are used again, as many lists do
		NSRange shown = [l rowsInRect:l.visibleRect];
		for (NSUInteger r = shown.location; r < NSMaxRange(shown); r++) {
			Cell *cell = [l viewAtColumn:0 row:(NSInteger)r makeIfNecessary:NO];
			if (cell) [self row:rows[r] in:cell];
		}
		return;
	}
	[l reloadData];
	if (was >= 0 && was < (NSInteger)rows.count) [l selectRowIndexes:[NSIndexSet indexSetWithIndex:was] byExtendingSelection:NO];
}

- (NSWindow *)windowOf:(CGFloat)high {
	NSWindow *w = [[NSWindow alloc] initWithContentRect:NSMakeRect(80, 80, 540, high) styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskResizable backing:NSBackingStoreBuffered defer:NO];
	w.releasedWhenClosed = NO;
	w.contentView = [[Down alloc] initWithFrame:NSMakeRect(0, 0, 540, high)];
	w.animationBehavior = NSWindowAnimationBehaviorNone;
	if (!self.seen) { // there for Accessibility, and for nobody's eyes or pointer
		w.alphaValue = 0;
		w.ignoresMouseEvents = YES;
		w.collectionBehavior = NSWindowCollectionBehaviorTransient;
	}
	return w;
}

// end takes the box in front away. Its buttons stay in it.
- (void)end {
	if (!self.sheet) return;
	[self.window endSheet:self.sheet];
	[self.closed addObject:self.sheet];
	self.sheet = nil;
	for (NSString *is in self.views.allKeys) if ([is hasPrefix:@"box/"]) [self.views removeObjectForKey:is];
}

- (void)show:(NSArray<Thing *> *)all {
	self.drawing = YES;
	if (!all.count) {
		[self end];
		[self.window close];
		if (self.window) [self.closed addObject:self.window];
		self.window = nil;
		[self.views removeAllObjects];
	} else {
		if (!self.window) {
			self.window = [self windowOf:760];
			if (self.seen) [NSApp activateIgnoringOtherApps:YES];
			else [self.window orderBack:nil];
			self.seen ? [self.window makeKeyAndOrderFront:nil] : [self.window makeKeyWindow]; // in its app alone, which is not the one in front
		}
		self.window.title = all[0].name;
		NSMutableSet<NSString *> *used = [NSMutableSet new];
		NSMutableArray<Thing *> *plain = [NSMutableArray new];
		Thing *box = nil;
		for (Thing *t in all[0].inside) if ([t.kind isEqual:@"dialog"]) box = t; else [plain addObject:t];
		[self draw:plain in:self.window.contentView as:@"" used:used];
		if (box && !self.sheet) { self.sheet = [self windowOf:200]; [self.window beginSheet:self.sheet completionHandler:nil]; }
		if (!box) [self end];
		if (box) { self.sheet.title = box.name; [self draw:box.inside in:self.sheet.contentView as:@"box" used:used]; }
		for (NSString *is in self.views.allKeys) if (![used containsObject:is]) { [self.views[is] removeFromSuperview]; [self.views removeObjectForKey:is]; }
	}
	self.drawing = NO;
}

@end

static NSArray<Thing *> *things(const window_item *items, int n) {
	NSMutableArray<Thing *> *all = [NSMutableArray new];
	for (int i = 0; i < n; i++) {
		Thing *t = [Thing new];
		t.kind = str(items[i].kind); t.name = str(items[i].name); t.value = str(items[i].value); t.hint = str(items[i].hint); t.html = str(items[i].html);
		t.at = i; t.parent = items[i].parent; t.state = items[i].state; t.enabled = items[i].enabled; t.inside = [NSMutableArray new];
		if (t.parent >= 0) [all[t.parent].inside addObject:t];
		[all addObject:t];
	}
	return all;
}

void window_show(const window_item *items, int n) { [desk show:things(items, n)]; }

static NSMenu *menuOf(Thing *t) {
	NSMenu *m = [[NSMenu alloc] initWithTitle:t.name];
	m.autoenablesItems = NO;
	for (Thing *in in t.inside) {
		if ([in.kind isEqual:@"menu"]) return menuOf(in);
		NSMenuItem *c = [m addItemWithTitle:in.name action:@selector(chose:) keyEquivalent:@""];
		c.tag = in.at;
		c.target = desk;
		c.enabled = in.enabled;
		c.keyEquivalentModifierMask = 0;
		for (NSString *part in [in.hint componentsSeparatedByString:@"+"]) {
			NSDictionary *held = @{@"cmd": @(NSEventModifierFlagCommand), @"shift": @(NSEventModifierFlagShift), @"ctrl": @(NSEventModifierFlagControl), @"opt": @(NSEventModifierFlagOption)};
			NSDictionary *named = @{@"return": @"\r", @"delete": @"\b", @"left": @"\uF702", @"right": @"\uF703", @"up": @"\uF700", @"down": @"\uF701", @"space": @" ", @"esc": @"\e", @"tab": @"\t"};
			if (held[part]) c.keyEquivalentModifierMask |= [held[part] unsignedIntegerValue];
			else c.keyEquivalent = named[part] ?: part;
		}
		if (in.inside.count) c.submenu = menuOf(in);
	}
	return m;
}

void window_menus(const window_item *items, int n) {
	NSMenu *bar = [NSMenu new];
	[bar addItemWithTitle:@"" action:nil keyEquivalent:@""].submenu = [[NSMenu alloc] initWithTitle:@"Test"]; // the app's own, that macOS names
	for (Thing *t in things(items, n)) if (t.parent < 0) [bar addItemWithTitle:t.name action:nil keyEquivalent:@""].submenu = menuOf(t);
	NSApp.mainMenu = bar;
}

void window_loop(int seen) {
	@autoreleasepool {
		[NSApplication sharedApplication];
		[NSApp setActivationPolicy:seen ? NSApplicationActivationPolicyRegular : NSApplicationActivationPolicyAccessory];
		desk = [Desk new];
		desk.seen = seen;
		desk.views = [NSMutableDictionary new];
		desk.closed = [NSMutableArray new];
		desk.drawn = [NSMapTable strongToStrongObjectsMapTable];
		desk.lists = [NSMapTable strongToStrongObjectsMapTable];
		[NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskKeyDown handler:^(NSEvent *e) { // as steps.Keys writes them
			NSMutableString *s = [NSMutableString new];
			if (e.modifierFlags & NSEventModifierFlagControl) [s appendString:@"ctrl+"];
			if (e.modifierFlags & NSEventModifierFlagOption) [s appendString:@"opt+"];
			if (e.modifierFlags & NSEventModifierFlagShift) [s appendString:@"shift+"];
			if (e.modifierFlags & NSEventModifierFlagCommand) [s appendString:@"cmd+"];
			NSDictionary *named = @{@36: @"return", @48: @"tab", @49: @"space", @51: @"delete", @53: @"esc", @123: @"left", @124: @"right", @125: @"down", @126: @"up", @116: @"page up", @121: @"page down", @115: @"home", @119: @"end"};
			[s appendString:named[@(e.keyCode)] ?: e.charactersIgnoringModifiers.lowercaseString ?: @""];
			windowDid(WINDOW_KEYS, 0, (char *)s.UTF8String);
			return e;
		}];
	}
	[NSApp run];
}

void window_end(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		[NSApp stop:nil]; // which it does once the next event comes
		[NSApp postEvent:[NSEvent otherEventWithType:NSEventTypeApplicationDefined location:NSZeroPoint modifierFlags:0 timestamp:0 windowNumber:0 context:nil subtype:0 data1:0 data2:0] atStart:YES];
	});
}

void window_first(uintptr_t what) { dispatch_async(dispatch_get_main_queue(), ^{ @autoreleasepool { windowFirst(what); } }); }

long window_held(void) {
	malloc_statistics_t all;
	malloc_zone_statistics(NULL, &all);
	return all.blocks_in_use;
}

void window_nudge(void) {
	CGPoint p = window_pointer();
	CGEventRef e = CGEventCreateMouseEvent(NULL, kCGEventMouseMoved, CGPointMake(p.x + 1, p.y), kCGMouseButtonLeft);
	CGEventPost(kCGHIDEventTap, e);
	CFRelease(e);
}

CGPoint window_pointer(void) {
	CGEventRef now = CGEventCreate(NULL);
	CGPoint p = CGEventGetLocation(now);
	CFRelease(now);
	return p;
}

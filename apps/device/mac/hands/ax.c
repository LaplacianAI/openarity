//go:build darwin

#include "ax.h"
#include "see.h"
#include <math.h>
#include <unistd.h>

enum { deepest = 120, longest = 10000 };

// text is a copy of what an app says, in UTF-8. Of its letters none is lost,
// as what stands behind the first so many of them may be written over.
static char *text(CFTypeRef v) {
	if (v && CFGetTypeID(v) == CFAttributedStringGetTypeID()) v = CFAttributedStringGetString(v);
	if (v && CFGetTypeID(v) == CFURLGetTypeID()) v = CFURLGetString(v);
	if (!v || CFGetTypeID(v) != CFStringGetTypeID()) return NULL;
	CFIndex letters = CFStringGetLength(v), used = 0;
	if (letters == 0) return NULL;
	CFIndex room = CFStringGetMaximumSizeForEncoding(letters, kCFStringEncodingUTF8);
	char *s = malloc(room + 1);
	CFStringGetBytes(v, CFRangeMake(0, letters), kCFStringEncodingUTF8, '?', false, (UInt8 *)s, room, &used);
	for (CFIndex i = 0; i < used; i++) if (!s[i]) s[i] = ' ';
	s[used] = 0;
	return s;
}

static int same(const char *a, const char *b) { return a && b && !strcmp(a, b); }

static int is(const char *s, const char *const *of) {
	for (; *of; of++) if (same(s, *of)) return 1;
	return 0;
}

// asked is what an app says to several questions about one thing, asked in one
// go, which is what makes it quick to read a window. NULL is no answer to one.
static CFArrayRef asked(AXUIElementRef el, CFArrayRef questions, CFTypeRef *say, int *error) {
	CFArrayRef got = NULL;
	*error = AXUIElementCopyMultipleAttributeValues(el, questions, 0, &got);
	if (*error || !got) return NULL;
	for (CFIndex i = 0; i < CFArrayGetCount(questions); i++) {
		CFTypeRef v = CFArrayGetValueAtIndex(got, i);
		int none = CFGetTypeID(v) == CFNullGetTypeID() || (CFGetTypeID(v) == AXValueGetTypeID() && AXValueGetType(v) == kAXValueTypeAXError);
		say[i] = none ? NULL : v;
	}
	return got;
}

static CFArrayRef questions(CFStringRef *of, int n) { return CFArrayCreate(NULL, (const void **)of, n, &kCFTypeArrayCallBacks); }

static CFTypeRef ask(AXUIElementRef el, CFStringRef what) {
	CFTypeRef v = NULL;
	return AXUIElementCopyAttributeValue(el, what, &v) == kAXErrorSuccess ? v : NULL;
}

static int isYes(CFTypeRef v, int otherwise) { return v && CFGetTypeID(v) == CFBooleanGetTypeID() ? CFBooleanGetValue(v) : otherwise; }

static int number(CFTypeRef v, int otherwise) {
	int n = otherwise;
	if (v && CFGetTypeID(v) == CFNumberGetTypeID()) CFNumberGetValue(v, kCFNumberIntType, &n);
	return v && CFGetTypeID(v) == CFBooleanGetTypeID() ? CFBooleanGetValue(v) : n;
}

static ax_item *more(ax_items *all) {
	if (all->n == all->room) all->list = realloc(all->list, (all->room = all->room ? all->room * 2 : 256) * sizeof(ax_item));
	ax_item *it = &all->list[all->n++];
	*it = (ax_item){.parent = -1, .page = -1, .enabled = 1, .on = -1};
	return it;
}

void ax_free(ax_items all) {
	for (int i = 0; i < all.n; i++) {
		ax_item it = all.list[i];
		CFRelease(it.el);
		free(it.role); free(it.subrole); free(it.name); free(it.value); free(it.hint); free(it.to);
	}
	free(all.list);
	if (all.cursor) CFRelease(all.cursor);
}

// What is asked of everything. Three questions more cost a web page as much time
// as all of these, so they are asked only of what should have a name and has none.
enum { ROLE, SUBROLE, TITLE, SAYS, VALUE, PLACE, SIZE, ENABLED, KIDS, WHERE, EACH };

static const char *const ticks[] = {"AXCheckBox", "AXRadioButton", NULL};
static const char *const boxes[] = {"AXTextField", "AXTextArea", "AXComboBox", NULL};
static const char *const oneLine[] = {"AXTextField", "AXComboBox", NULL};
static const char *const named[] = {"AXButton", "AXLink", "AXMenuButton", "AXPopUpButton", "AXCheckBox", "AXRadioButton", "AXTextField", "AXTextArea", "AXComboBox", NULL};
static const char *const whole[] = {"AXButton", "AXLink", NULL}; // with a name, what is in it only says that again
static const char *const lists[] = {"AXTable", "AXOutline", NULL};
static const char *const apart[] = {"AXSheet", "AXPopover", "AXMenu", "AXDrawer", NULL}; // may stand out of what they are in
static const char *const trim[] = {"AXScrollBar", "AXColumn", "AXSplitter", "AXGrowArea", "AXRuler", NULL};
static const char *const frame[] = {"AXCloseButton", "AXMinimizeButton", "AXZoomButton", "AXFullScreenButton", NULL};

static void nameless(ax_item *it) {
	static CFArrayRef q;
	if (!q) q = questions((CFStringRef[]){kAXPlaceholderValueAttribute, kAXHelpAttribute, kAXTitleUIElementAttribute}, 3);
	CFTypeRef say[3];
	int error;
	CFArrayRef got = asked(it->el, q, say, &error);
	if (!got) return;
	if (say[2] && CFGetTypeID(say[2]) == AXUIElementGetTypeID()) { // the words beside it that are its name
		CFTypeRef v = ask((AXUIElementRef)say[2], kAXValueAttribute);
		if (!(it->name = text(v))) { CFTypeRef t = ask((AXUIElementRef)say[2], kAXTitleAttribute); it->name = text(t); if (t) CFRelease(t); }
		if (v) CFRelease(v);
	}
	if (!(it->hint = text(say[0]))) it->hint = text(say[1]);
	CFRelease(got);
}

// spelled is what a box holds whose names are things of their own in it, as who
// gets a mail. In its text each is only a sign that something stands there.
static char *spelled(CFTypeRef v, CFTypeRef kids) {
	const UniChar thing = 0xFFFC;
	CFStringRef sign = CFStringCreateWithCharacters(NULL, &thing, 1);
	char *out = NULL;
	if (v && CFGetTypeID(v) == CFStringGetTypeID() && kids && CFGetTypeID(kids) == CFArrayGetTypeID() && CFStringFind(v, sign, 0).location != kCFNotFound) {
		CFMutableStringRef s = CFStringCreateMutable(NULL, 0);
		CFIndex kid = 0, n = CFStringGetLength(v), plain = 0;
		for (CFIndex i = 0; i < n; i++) {
			UniChar c = CFStringGetCharacterAtIndex(v, i);
			if ((c == thing || !plain) && CFStringGetLength(s)) CFStringAppend(s, CFSTR(", "));
			plain = c != thing;
			if (plain) { CFStringAppendCharacters(s, &c, 1); continue; }
			CFTypeRef name = NULL;
			for (CFStringRef *say = (CFStringRef[]){kAXValueAttribute, kAXTitleAttribute, kAXDescriptionAttribute, NULL}; *say && !name && kid < CFArrayGetCount(kids); say++) {
				name = ask((AXUIElementRef)CFArrayGetValueAtIndex(kids, kid), *say);
				if (name && (CFGetTypeID(name) != CFStringGetTypeID() || !CFStringGetLength(name))) { CFRelease(name); name = NULL; }
			}
			kid++;
			CFStringAppend(s, name ? name : CFSTR("?")); // someone, and nobody knows who
			if (name) CFRelease(name);
		}
		out = text(s);
		CFRelease(s);
	}
	CFRelease(sign);
	return out;
}

// offers is 0 where a thing offers to do something, and takes where it lets something
// be set. Else each is why not: that it does not, or that the thing has gone.
static int offers(AXUIElementRef el, CFStringRef action) {
	CFArrayRef names = NULL;
	int e = AXUIElementCopyActionNames(el, &names);
	if (!e && !(names && CFArrayContainsValue(names, CFRangeMake(0, CFArrayGetCount(names)), action))) e = kAXErrorActionUnsupported;
	if (names) CFRelease(names);
	return e;
}

static int takes(AXUIElementRef el, CFStringRef what) {
	Boolean yes = false;
	int e = AXUIElementIsAttributeSettable(el, what, &yes);
	return e || yes ? e : kAXErrorAttributeUnsupported;
}

// fill is one thing with all it tells. It gives the answers, for what is in it.
static CFArrayRef fill(ax_items *all, AXUIElementRef el, int parent, CFTypeRef *say, int *error) {
	static CFArrayRef q;
	if (!q) q = questions((CFStringRef[]){kAXRoleAttribute, kAXSubroleAttribute, kAXTitleAttribute, kAXDescriptionAttribute, kAXValueAttribute,
		kAXPositionAttribute, kAXSizeAttribute, kAXEnabledAttribute, kAXChildrenAttribute, kAXURLAttribute}, EACH);
	CFArrayRef got = asked(el, q, say, error);
	if (!got) return NULL;
	ax_item *it = more(all);
	it->el = (AXUIElementRef)CFRetain(el);
	it->parent = parent;
	it->role = text(say[ROLE]);
	it->subrole = text(say[SUBROLE]);
	if (!(it->name = text(say[TITLE]))) it->name = text(say[SAYS]);
	if (!it->name && is(it->role, named)) nameless(it);
	if (is(it->role, ticks)) it->on = number(say[VALUE], -1);
	else if (!same(it->subrole, "AXSecureTextField")) { // what a password box holds is not looked at
		if (is(it->role, oneLine)) it->value = spelled(say[VALUE], say[KIDS]);
		if (!it->value) it->value = text(say[VALUE]);
	}
	if (same(it->role, "AXLink")) it->to = text(say[WHERE]);
	if (say[PLACE] && CFGetTypeID(say[PLACE]) == AXValueGetTypeID()) { CGPoint p = {0}; AXValueGetValue(say[PLACE], kAXValueTypeCGPoint, &p); it->x = p.x; it->y = p.y; }
	if (say[SIZE] && CFGetTypeID(say[SIZE]) == AXValueGetTypeID()) { CGSize z = {0}; AXValueGetValue(say[SIZE], kAXValueTypeCGSize, &z); it->w = z.width; it->h = z.height; }
	it->enabled = isYes(say[ENABLED], 1);
	it->focused = all->cursor && CFEqual(all->cursor, el);
	return got;
}

static void drop(ax_items *all) {
	ax_items last = {.list = malloc(sizeof(ax_item)), .n = 1};
	last.list[0] = all->list[--all->n];
	ax_free(last);
}

static void walk(ax_items *all, AXUIElementRef el, int parent, CGRect seen, int page, int depth);

static void walkAll(ax_items *all, CFTypeRef kids, int parent, CGRect seen, int page, int depth) {
	if (!kids || CFGetTypeID(kids) != CFArrayGetTypeID()) return;
	for (CFIndex i = 0; i < CFArrayGetCount(kids); i++) walk(all, (AXUIElementRef)CFArrayGetValueAtIndex(kids, i), parent, seen, page, depth);
}

// walk reads one thing and what is in it, as far as it can be seen. What lies
// outside the window, or is scrolled out of the part it is in, is left out:
// of a long page that is most of the work.
static void walk(ax_items *all, AXUIElementRef el, int parent, CGRect seen, int page, int depth) {
	if (CFAbsoluteTimeGetCurrent() > all->until || depth > deepest || all->n >= longest) all->cut = 1;
	if (all->cut) return;
	CFTypeRef say[EACH];
	int error;
	CFArrayRef got = fill(all, el, parent, say, &error);
	if (!got) {
		if (depth == 0) all->error = error;
		else if (error == kAXErrorCannotComplete) all->cut = 1; // the rest went just now
		return;
	}
	int me = all->n - 1;
	ax_item it = all->list[me];
	CGRect at = CGRectMake(it.x, it.y, it.w, it.h);
	// What has no size may hold something that has. By itself it is nothing they can see.
	int flat = it.w <= 1 || it.h <= 1, thing = is(it.role, named) || same(it.role, "AXStaticText");
	int out = depth > 0 && !is(it.role, apart) && (flat ? thing && !CGRectContainsPoint(seen, at.origin) : !CGRectIntersectsRect(seen, at));
	int title = depth == 1 && same(it.role, "AXStaticText") && same(it.value, all->list[0].name);
	if (out || title || is(it.role, trim) || is(it.subrole, frame)) { drop(all); CFRelease(got); return; }
	if (depth == 0 || is(it.role, apart)) seen = at;
	else if (same(it.role, "AXScrollArea") && it.w > 1 && it.h > 1) seen = CGRectIntersection(seen, at);
	if (same(it.role, "AXWebArea")) page = me;
	all->list[me].page = page;
	if (page >= 0 && same(it.role, "AXRow")) all->list[me].idle = offers(el, kAXPressAction) && takes(el, kAXSelectedAttribute);
	CFTypeRef rows = NULL;
	if (is(it.role, boxes) || (it.name && is(it.role, whole)) || same(it.role, "AXStaticText")) ;
	else if (page < 0 && is(it.role, lists) && (rows = ask(el, kAXVisibleRowsAttribute))) { // a mailbox has thousands that do not show
		CFTypeRef head = ask(el, kAXHeaderAttribute);
		if (head && CFGetTypeID(head) == AXUIElementGetTypeID()) walk(all, (AXUIElementRef)head, me, seen, page, depth + 1);
		if (head) CFRelease(head);
		walkAll(all, rows, me, seen, page, depth + 1);
		CFRelease(rows);
	} else walkAll(all, say[KIDS], me, seen, page, depth + 1);
	CFRelease(got);
}

// cursorToo adds what has the cursor to a reading that was cut before it came there, with the web page it stands
// in, as a page is typed in by ways of its own. Where nobody can tell whether it stands in one, it is left out.
static void cursorToo(ax_items *all) {
	CFTypeRef say[EACH];
	int error, page = -1, far = 0, known = 0;
	CFArrayRef got = fill(all, (AXUIElementRef)all->cursor, 0, say, &error);
	if (!got) return;
	CFRelease(got);
	int me = all->n - 1;
	for (CFTypeRef at = CFRetain(all->cursor), up; at; at = up) {
		CFTypeRef role = ask((AXUIElementRef)at, kAXRoleAttribute);
		int web = role && CFEqual(role, CFSTR("AXWebArea"));
		known = web || (role && (CFEqual(role, kAXWindowRole) || CFEqual(role, kAXApplicationRole)));
		if (role) CFRelease(role);
		if (web) {
			for (int i = 0; page < 0 && i < all->n; i++) if (CFEqual(all->list[i].el, at)) page = i;
			if (page < 0 && (got = fill(all, (AXUIElementRef)at, 0, say, &error))) {
				CFRelease(got);
				page = all->n - 1;
				all->list[page].page = page;
			}
			known = page >= 0;
		}
		up = known || web || ++far > deepest || CFAbsoluteTimeGetCurrent() > all->until + .5 ? NULL : ask((AXUIElementRef)at, kAXParentAttribute);
		CFRelease(at);
	}
	if (known) all->list[me].page = page;
	else drop(all); // it is the last: no page was added
}

ax_items ax_window(int pid, double most) {
	ax_items all = {.until = CFAbsoluteTimeGetCurrent() + most};
	AXUIElementRef app = AXUIElementCreateApplication(pid);
	CFTypeRef w = NULL;
	all.error = AXUIElementCopyAttributeValue(app, kAXFocusedWindowAttribute, &w);
	if (!w && all.error != kAXErrorCannotComplete && all.error != kAXErrorAPIDisabled) {
		w = ask(app, kAXMainWindowAttribute);
		CFTypeRef wins = w ? NULL : ask(app, kAXWindowsAttribute);
		if (wins && CFGetTypeID(wins) == CFArrayGetTypeID() && CFArrayGetCount(wins) > 0) w = CFRetain(CFArrayGetValueAtIndex(wins, 0));
		if (wins) CFRelease(wins);
	}
	for (CFTypeRef role = NULL, up; w && (role = ask((AXUIElementRef)w, kAXRoleAttribute)); w = up) { // a box in front counts as one
		int box = CFEqual(role, kAXSheetRole);
		CFRelease(role);
		if (!box || !(up = ask((AXUIElementRef)w, kAXParentAttribute))) break;
		CFRelease(w);
	}
	if (w) {
		all.error = 0;
		all.cursor = ask(app, kAXFocusedUIElementAttribute);
		walk(&all, (AXUIElementRef)w, -1, CGRectZero, -1, 0);
		CFRelease(w);
		int has = !all.cut || !all.n || !all.cursor;
		for (int i = 0; !has && i < all.n; i++) has = all.list[i].focused;
		if (!has) cursorToo(&all); // where the cursor is can be told all the same
	} else if (all.error == kAXErrorNoValue || all.error == kAXErrorAttributeUnsupported) all.error = 0;
	CFRelease(app);
	return all;
}

ax_items ax_again(AXUIElementRef el) {
	ax_items all = {0};
	CFTypeRef say[EACH];
	CFArrayRef got = fill(&all, el, -1, say, &all.error);
	if (got) CFRelease(got);
	return all;
}

// ax_shown is whether what a thing was read in is still on show: the window is one of its
// app's, and a box in front is still on that. Many an app keeps what was closed, and a
// button in it answers as before.
int ax_shown(ax_items all, int at) {
	int e = kAXErrorSuccess;
	for (; !e && at >= 0; at = all.list[at].parent) {
		ax_item it = all.list[at];
		int top = it.parent < 0;
		if (top ? same(it.role, "AXMenuBar") : !is(it.role, apart)) continue;
		pid_t pid = 0;
		AXUIElementGetPid(it.el, &pid);
		AXUIElementRef in = top ? AXUIElementCreateApplication(pid) : (AXUIElementRef)CFRetain(all.list[it.parent].el);
		CFStringRef among[] = {top ? kAXFocusedWindowAttribute : kAXChildrenAttribute, kAXMainWindowAttribute, kAXWindowsAttribute};
		e = kAXErrorInvalidUIElement;
		for (int i = 0; e == kAXErrorInvalidUIElement && i < (top ? 3 : 1); i++) {
			CFTypeRef v = NULL;
			int not = AXUIElementCopyAttributeValue(in, among[i], &v);
			if (not == kAXErrorCannotComplete || not == kAXErrorAPIDisabled) e = not;
			if (v && (CFEqual(v, it.el) || (CFGetTypeID(v) == CFArrayGetTypeID() && CFArrayContainsValue(v, CFRangeMake(0, CFArrayGetCount(v)), it.el)))) e = kAXErrorSuccess;
			if (v) CFRelease(v);
		}
		CFRelease(in);
	}
	return e;
}

// Some menus hold what is the person's own: pages they were on, files they had
// open. Of those only the commands with a key are read. A list of files, or of what
// other apps offer, is never opened: macOS fills it as it is read, an icon each.
static int among(CFStringRef name, CFStringRef *of, int n, int starts) {
	for (int i = 0; i < n; i++) if (starts ? CFStringHasPrefix(name, of[i]) : CFStringCompare(name, of[i], kCFCompareCaseInsensitive) == kCFCompareEqualTo) return 1;
	return 0;
}

static int leftOut(CFStringRef name, int depth) {
	return depth == 1 ? among(name, (CFStringRef[]){CFSTR("Apple"), CFSTR("Profiles"), CFSTR("Help"), CFSTR("Services")}, 4, 0)
		: among(name, (CFStringRef[]){CFSTR("Open Recent"), CFSTR("Recent"), CFSTR("Services"), CFSTR("Share"), CFSTR("Open With")}, 5, 1);
}

static const int apples = 2; // the menu that every app has, whose lists are left closed in any language

static int theirs(CFStringRef name) { return among(name, (CFStringRef[]){CFSTR("History"), CFSTR("Bookmarks"), CFSTR("Window")}, 3, 0); }

static void walkMenu(ax_items *all, AXUIElementRef el, int parent, int depth, int own, int every) {
	enum { ROLE, TITLE, ENABLED, KIDS, SIGN, CODE, MODS, EACH };
	static CFArrayRef q;
	if (!q) q = questions((CFStringRef[]){kAXRoleAttribute, kAXTitleAttribute, kAXEnabledAttribute, kAXChildrenAttribute,
		kAXMenuItemCmdCharAttribute, kAXMenuItemCmdVirtualKeyAttribute, kAXMenuItemCmdModifiersAttribute}, EACH);
	if (CFAbsoluteTimeGetCurrent() > all->until || all->n >= longest) all->cut = 1;
	if (all->cut || depth > 10) return;
	CFTypeRef say[EACH];
	int error;
	CFArrayRef got = asked(el, q, say, &error);
	if (!got) {
		if (depth == 0) all->error = error;
		else if (error == kAXErrorCannotComplete) all->cut = 1;
		return;
	}
	CFStringRef name = say[TITLE] && CFGetTypeID(say[TITLE]) == CFStringGetTypeID() && CFStringGetLength(say[TITLE]) ? say[TITLE] : NULL;
	char *sign = text(say[SIGN]);
	int code = number(say[CODE], -1), key = sign || code > 0;
	if (name && depth == 1) own = CFEqual(name, CFSTR("Apple")) ? apples : theirs(name);
	int out = name && (depth == 1 ? !every : own != apples) && leftOut(name, depth);
	if (!out && (!name || every || !own || depth == 1 || key)) {
		int me = all->n;
		ax_item *it = more(all);
		it->el = (AXUIElementRef)CFRetain(el);
		it->parent = parent;
		it->role = text(say[ROLE]);
		it->name = text(name);
		it->enabled = isYes(say[ENABLED], 1);
		it->value = sign;
		it->code = code;
		it->mods = key ? number(say[MODS], 0) : -1;
		if (say[KIDS] && CFGetTypeID(say[KIDS]) == CFArrayGetTypeID() && (own != apples || depth < 3))
			for (CFIndex i = 0; i < CFArrayGetCount(say[KIDS]); i++) walkMenu(all, (AXUIElementRef)CFArrayGetValueAtIndex(say[KIDS], i), me, depth + 1, own, every);
	} else free(sign);
	CFRelease(got);
}

ax_items ax_menus(int pid, double most, int every) {
	ax_items all = {.until = CFAbsoluteTimeGetCurrent() + most};
	AXUIElementRef app = AXUIElementCreateApplication(pid);
	CFTypeRef bar = NULL;
	all.error = AXUIElementCopyAttributeValue(app, kAXMenuBarAttribute, &bar);
	if (bar) { walkMenu(&all, (AXUIElementRef)bar, -1, 0, 0, every); CFRelease(bar); }
	CFRelease(app);
	return all;
}

void ax_patience(float seconds) {
	AXUIElementRef every = AXUIElementCreateSystemWide();
	AXUIElementSetMessagingTimeout(every, seconds);
	CFRelease(every);
}

void ax_ask(void) {
	CFDictionaryRef how = CFDictionaryCreate(NULL, (const void *[]){kAXTrustedCheckOptionPrompt}, (const void *[]){kCFBooleanTrue}, 1, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	AXIsProcessTrustedWithOptions(how);
	CFRelease(how);
}

// Chrome and what is built from it tell what is on a page only once they are
// asked to. The first way is the gentle one, and Chrome itself refuses it.
int ax_wake(int pid, int on) {
	AXUIElementRef app = AXUIElementCreateApplication(pid);
	int e = AXUIElementSetAttributeValue(app, CFSTR("AXManualAccessibility"), on ? kCFBooleanTrue : kCFBooleanFalse);
	if (e || !on) e = AXUIElementSetAttributeValue(app, CFSTR("AXEnhancedUserInterface"), on ? kCFBooleanTrue : kCFBooleanFalse);
	CFRelease(app);
	return e;
}

// act has a thing do what it offers to. What an app answers to that is not gone by: it
// may say that it failed, where its window changed with what it did. Nor is it waited
// for: a button of macOS shows for a tenth of a second that it is pressed before it
// answers, and one that brings up a box may do so only once that is answered. What
// came of it shows in the window.
static int act(AXUIElementRef el, CFStringRef action) {
	int e = offers(el, action);
	if (e) return e;
	AXUIElementSetMessagingTimeout(el, 0.03);
	AXUIElementPerformAction(el, action);
	AXUIElementSetMessagingTimeout(el, 0); // as for all others
	return kAXErrorSuccess;
}

// give sets something, where a thing takes that. The answer is worth as little.
static int give(AXUIElementRef el, CFStringRef what, CFTypeRef v) {
	int e = takes(el, what);
	if (!e) AXUIElementSetAttributeValue(el, what, v);
	return e;
}

int ax_press(AXUIElementRef el) { return act(el, kAXPressAction); }

int ax_confirms(AXUIElementRef field) { return offers(field, kAXConfirmAction) == kAXErrorSuccess; }

int ax_confirm(AXUIElementRef field) { return act(field, kAXConfirmAction); }

// ax_pick picks a row by itself, or through the list it is in.
int ax_pick(AXUIElementRef row) {
	int e = give(row, kAXSelectedAttribute, kCFBooleanTrue);
	CFTypeRef list = e == kAXErrorAttributeUnsupported ? ask(row, kAXParentAttribute) : NULL;
	if (!list) return e;
	CFArrayRef one = CFArrayCreate(NULL, (const void *[]){row}, 1, &kCFTypeArrayCallBacks);
	e = give((AXUIElementRef)list, kAXSelectedRowsAttribute, one);
	CFRelease(one);
	CFRelease(list);
	return e;
}

// ax_open opens a file or a folder. Its row knows how, or something in it.
static int openIn(AXUIElementRef el, int depth) {
	int e = act(el, CFSTR("AXOpen"));
	CFTypeRef kids = e == kAXErrorActionUnsupported && depth < 4 ? ask(el, kAXChildrenAttribute) : NULL;
	if (kids && CFGetTypeID(kids) == CFArrayGetTypeID())
		for (CFIndex i = 0; i < CFArrayGetCount(kids) && e == kAXErrorActionUnsupported; i++) e = openIn((AXUIElementRef)CFArrayGetValueAtIndex(kids, i), depth + 1);
	if (kids) CFRelease(kids);
	return e;
}

int ax_open(AXUIElementRef el) { return openIn(el, 0); }

// A web page does what it is told a moment later, and a busy Mac tells of it later still.
// This is how long that is waited for.
static const double moment = 0.4;

static int later(double until) {
	usleep(4000);
	return CFAbsoluteTimeGetCurrent() < until;
}

// ax_cursor puts the cursor in a field, and says so only once it is there: what is
// typed goes where the app has it, whatever the field says.
int ax_cursor(int pid, AXUIElementRef field, double most) {
	int e = give(field, kAXFocusedAttribute, kCFBooleanTrue);
	if (e) return e;
	AXUIElementRef app = AXUIElementCreateApplication(pid);
	double until = CFAbsoluteTimeGetCurrent() + most;
	do {
		CFTypeRef now = ask(app, kAXFocusedUIElementAttribute), own = now ? NULL : ask(field, kAXFocusedAttribute);
		e = (now ? CFEqual(now, field) : isYes(own, 0)) ? kAXErrorSuccess : kAXErrorAttributeUnsupported;
		if (now) CFRelease(now);
		if (own) CFRelease(own);
	} while (e && later(until));
	CFRelease(app);
	return e;
}

static int set(AXUIElementRef el, CFStringRef what, const char *s) {
	CFStringRef t = CFStringCreateWithCString(NULL, s, kCFStringEncodingUTF8);
	if (!t) return kAXErrorAttributeUnsupported;
	int e = give(el, what, t);
	CFRelease(t);
	return e;
}

int ax_put(AXUIElementRef field, const char *s) { return set(field, kAXValueAttribute, s); }

int ax_replace(AXUIElementRef field, const char *s) { return set(field, kAXSelectedTextAttribute, s); }

// operate puts a text where something is marked in a page, or where its cursor is.
static int operate(AXUIElementRef page, CFStringRef s) {
	CFTypeRef where = ask(page, CFSTR("AXSelectedTextMarkerRange")), did = NULL;
	if (!where) return kAXErrorAttributeUnsupported;
	CFArrayRef ranges = CFArrayCreate(NULL, (const void *[]){where}, 1, &kCFTypeArrayCallBacks);
	CFDictionaryRef what = CFDictionaryCreate(NULL,
		(const void *[]){CFSTR("AXTextOperationType"), CFSTR("AXTextOperationMarkerRanges"), CFSTR("AXTextOperationReplacementString"), CFSTR("AXTextOperationSmartReplace")},
		(const void *[]){CFSTR("TextOperationReplace"), ranges, s, kCFBooleanFalse}, 4, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	AXUIElementCopyParameterizedAttributeValue(page, CFSTR("AXTextOperation"), what, &did);
	CFRelease(what);
	CFRelease(ranges);
	CFRelease(where);
	if (did) CFRelease(did);
	return kAXErrorSuccess;
}

// ax_operates is whether a page does operations on its text, as those of Safari and Mail
// do. A box in one of these says that it lets what is marked be replaced as other boxes do,
// and then does nothing.
int ax_operates(AXUIElementRef page) {
	CFArrayRef does = NULL;
	AXUIElementCopyParameterizedAttributeNames(page, &does);
	int yes = does && CFArrayContainsValue(does, CFRangeMake(0, CFArrayGetCount(does)), CFSTR("AXTextOperation"));
	if (does) CFRelease(does);
	return yes;
}

// ax_operate replaces what is marked in a page, or puts a text where its cursor is. One that
// replaces something gives the new words the capitals of the old, so that goes first.
int ax_operate(AXUIElementRef page, const char *s, int marked) {
	CFStringRef t = CFStringCreateWithCString(NULL, s, kCFStringEncodingUTF8);
	int e = marked ? operate(page, CFSTR("")) : kAXErrorSuccess;
	if (!e) e = t ? operate(page, t) : kAXErrorAttributeUnsupported;
	if (t) CFRelease(t);
	return e;
}

// ax_parts is whether a box of a page has more in it than its text tells, which is lost
// once all of it is given anew: links, pictures, a mail that is quoted. Where some of the
// text stays (adds), how that is set counts as well: one that can be set has runs in it.
int ax_parts(AXUIElementRef field, int adds) {
	CFTypeRef kids = ask(field, kAXChildrenAttribute);
	int yes = 0;
	for (CFIndex i = 0; kids && !yes && i < CFArrayGetCount(kids); i++) {
		AXUIElementRef kid = (AXUIElementRef)CFArrayGetValueAtIndex(kids, i);
		CFTypeRef role = ask(kid, kAXRoleAttribute), sub = ask(kid, kAXSubroleAttribute);
		int text = role && CFEqual(role, kAXStaticTextRole), empty = sub && CFEqual(sub, CFSTR("AXEmptyGroup"));
		yes = !empty && (adds || !text);
		if (role) CFRelease(role);
		if (sub) CFRelease(sub);
	}
	if (kids) CFRelease(kids);
	return yes;
}

// ax_formatted is whether a box of a page in Chrome, or in an app that is made with it, is one
// for formatted text. Chrome puts a text in that and does not tell the page: a page that
// keeps the text itself has the old one back in a moment, and another never knows of the
// new one and sends nothing. Such a box has its text in it as a thing of its own, or a
// paragraph, and a field of a form has neither. One that is empty may tell of nothing yet.
int ax_formatted(AXUIElementRef field) {
	CFTypeRef by = ask(field, CFSTR("ChromeAXNodeId")), kids = by ? ask(field, kAXChildrenAttribute) : NULL;
	int yes = 0;
	for (CFIndex i = 0; kids && !yes && i < CFArrayGetCount(kids); i++) {
		CFTypeRef role = ask((AXUIElementRef)CFArrayGetValueAtIndex(kids, i), kAXRoleAttribute);
		yes = role && (CFEqual(role, kAXStaticTextRole) || CFEqual(role, kAXGroupRole));
		if (role) CFRelease(role);
	}
	if (kids) CFRelease(kids);
	if (by) CFRelease(by);
	return yes;
}

long ax_length(AXUIElementRef field) {
	CFTypeRef v = ask(field, kAXNumberOfCharactersAttribute);
	long n = -1;
	if (v && CFGetTypeID(v) == CFNumberGetTypeID()) CFNumberGetValue(v, kCFNumberLongType, &n);
	if (v) CFRelease(v);
	return n;
}

// ax_mark marks a part of a field, and says so only once the field does: what comes
// next replaces what is marked, or stands where the cursor is.
int ax_mark(AXUIElementRef field, long from, long count) {
	CFRange r = {from, count}, now = {-1, -1};
	AXValueRef v = AXValueCreate(kAXValueTypeCFRange, &r);
	int e = give(field, kAXSelectedTextRangeAttribute, v);
	CFRelease(v);
	if (e) return e;
	double until = CFAbsoluteTimeGetCurrent() + moment;
	do {
		CFTypeRef is = ask(field, kAXSelectedTextRangeAttribute);
		if (is && CFGetTypeID(is) == AXValueGetTypeID()) AXValueGetValue(is, kAXValueTypeCFRange, &now);
		if (is) CFRelease(is);
		if (now.location == from && now.length == count) return kAXErrorSuccess;
	} while (later(until));
	return kAXErrorAttributeUnsupported;
}

// ax_marked is the text that is marked in a field, which takes a moment after the keys for it.
// It is "" where nothing is, and NULL where the field does not say.
char *ax_marked(AXUIElementRef field) {
	double until = CFAbsoluteTimeGetCurrent() + moment;
	char *s = NULL;
	do {
		free(s);
		CFTypeRef v = ask(field, kAXSelectedTextAttribute);
		s = text(v);
		if (!s && v) s = strdup("");
		if (v) CFRelease(v);
	} while ((!s || !*s) && later(until));
	return s;
}

static CGSize size(AXUIElementRef el) {
	CFTypeRef v = ask(el, kAXSizeAttribute);
	CGSize z = {0};
	if (v && CFGetTypeID(v) == AXValueGetTypeID()) AXValueGetValue(v, kAXValueTypeCGSize, &z);
	if (v) CFRelease(v);
	return z;
}

// ax_page_by moves what a part of a window shows by nearly its height, by its
// scroll bar. The part's own way is drawn out over a moment, and stands still in a
// window that is covered by others: it is for what has no bar.
int ax_page_by(AXUIElementRef area, int up) {
	CFTypeRef bar = ask(area, kAXVerticalScrollBarAttribute), kids = ask(area, kAXChildrenAttribute), v = bar ? ask((AXUIElementRef)bar, kAXValueAttribute) : NULL;
	int e = kAXErrorAttributeUnsupported;
	double at = -1, shows = size(area).height, all = 0;
	if (v && CFGetTypeID(v) == CFNumberGetTypeID()) CFNumberGetValue(v, kCFNumberDoubleType, &at);
	for (CFIndex i = 0; kids && i < CFArrayGetCount(kids); i++) all = fmax(all, size((AXUIElementRef)CFArrayGetValueAtIndex(kids, i)).height);
	if (at >= 0 && shows > 0 && all > shows) {
		double to = fmin(1, fmax(0, at + (up ? -0.85 : 0.85) * shows / (all - shows)));
		CFNumberRef n = CFNumberCreate(NULL, kCFNumberDoubleType, &to);
		e = give((AXUIElementRef)bar, kAXValueAttribute, n);
		CFRelease(n);
	}
	if (e == kAXErrorAttributeUnsupported) e = act(area, up ? CFSTR("AXScrollUpByPage") : CFSTR("AXScrollDownByPage"));
	if (bar) CFRelease(bar);
	if (kids) CFRelease(kids);
	if (v) CFRelease(v);
	return e;
}

int ax_answers(AXUIElementRef el) {
	CFTypeRef role = NULL;
	int e = AXUIElementCopyAttributeValue(el, kAXRoleAttribute, &role);
	if (role) CFRelease(role);
	return e;
}

char *ax_address(AXUIElementRef page) {
	CFTypeRef v = ask(page, kAXURLAttribute);
	char *s = text(v);
	if (v) CFRelease(v);
	return s;
}

int ax_loaded(AXUIElementRef page) {
	CFTypeRef v = ask(page, CFSTR("AXLoaded"));
	int yes = isYes(v, -1);
	if (v) CFRelease(v);
	return yes;
}

// ax_words is all the words of a page, also those far below, in four questions.
char *ax_words(AXUIElementRef page) {
	CFTypeRef a = ask(page, CFSTR("AXStartTextMarker")), b = ask(page, CFSTR("AXEndTextMarker")), range = NULL, s = NULL;
	if (a && b) {
		CFArrayRef ends = CFArrayCreate(NULL, (const void *[]){a, b}, 2, &kCFTypeArrayCallBacks);
		AXUIElementCopyParameterizedAttributeValue(page, CFSTR("AXTextMarkerRangeForUnorderedTextMarkers"), ends, &range);
		if (range) AXUIElementCopyParameterizedAttributeValue(page, CFSTR("AXStringForTextMarkerRange"), range, &s);
		CFRelease(ends);
	}
	char *out = text(s);
	if (a) CFRelease(a);
	if (b) CFRelease(b);
	if (range) CFRelease(range);
	if (s) CFRelease(s);
	return out;
}

// What the person holds down at the time is no part of these: each says itself
// what is held.
static void post(CGEventRef e, CGEventFlags held, int pid) {
	mouse_ours();
	CGEventSetFlags(e, held);
	if (pid) CGEventPostToPid(pid, e);
	else CGEventPost(kCGHIDEventTap, e);
	CFRelease(e);
}

// within is whether a thing is another one, or in it.
static int within(AXUIElementRef el, AXUIElementRef other) {
	int is = 0, far = 0;
	for (CFTypeRef at = CFRetain(el), up; at; at = up) {
		is = CFEqual(at, other);
		up = is || ++far > deepest ? NULL : ask((AXUIElementRef)at, kAXParentAttribute);
		CFRelease(at);
	}
	return is;
}

// What lies there may be a part of what is meant, or what holds it where an app tells no
// more. A box in front, another window or another app is neither, and where only the
// window is known there may be anything.
static int holds(AXUIElementRef el, AXUIElementRef what) {
	CFTypeRef role = ask(el, kAXRoleAttribute);
	int all = !role || CFEqual(role, kAXWindowRole) || CFEqual(role, kAXApplicationRole);
	if (role) CFRelease(role);
	return !all && within(what, el);
}

int ax_click(int pid, AXUIElementRef what, double x, double y, int times) {
	AXUIElementRef every = AXUIElementCreateSystemWide(), there = NULL;
	pid_t whose = 0;
	if (AXUIElementCopyElementAtPosition(every, x, y, &there) == kAXErrorSuccess && there) AXUIElementGetPid(there, &whose);
	int on = there && whose == pid && (within(there, what) || holds(there, what));
	if (there) CFRelease(there);
	CFRelease(every);
	if (!on) return 1;
	CGEventRef now = CGEventCreate(NULL);
	CGPoint back = CGEventGetLocation(now), p = {x, y};
	CFRelease(now);
	post(CGEventCreateMouseEvent(NULL, kCGEventMouseMoved, p, kCGMouseButtonLeft), 0, 0);
	usleep(12000); // some pages take a click only where the pointer is already
	for (int i = 1; i <= times; i++)
		for (int down = 1; down >= 0; down--) {
			CGEventRef e = CGEventCreateMouseEvent(NULL, down ? kCGEventLeftMouseDown : kCGEventLeftMouseUp, p, kCGMouseButtonLeft);
			CGEventSetIntegerValueField(e, kCGMouseEventClickState, i);
			post(e, 0, 0);
		}
	usleep(8000);
	CGWarpMouseCursorPosition(back);
	return 0;
}

// ax_turns is whether the wheel would change something at a place of an app's window, or nobody can tell. What
// lies there may be a part of what turns, as the knob of a slider is, so all that holds it is asked too.
int ax_turns(int pid, double x, double y) {
	static const char *const turning[] = {"AXSlider", "AXIncrementor", "AXTextField", "AXComboBox", "AXPopUpButton", NULL};
	static const char *const ends[] = {"AXWindow", "AXApplication", "AXWebArea", NULL};
	AXUIElementRef app = AXUIElementCreateApplication(pid), there = NULL;
	int yes = 1, far = 0;
	if (AXUIElementCopyElementAtPosition(app, x, y, &there) != kAXErrorSuccess) there = NULL;
	for (CFTypeRef at = there, up; at; at = up) {
		CFTypeRef role = ask((AXUIElementRef)at, kAXRoleAttribute);
		char *says = text(role);
		int end = is(says, ends);
		if (end) yes = 0;
		up = !says || end || is(says, turning) || ++far > deepest ? NULL : ask((AXUIElementRef)at, kAXParentAttribute);
		free(says);
		if (role) CFRelease(role);
		CFRelease(at);
	}
	CFRelease(app);
	return yes;
}

void ax_wheel(int pid, double x, double y, int by) {
	CGEventRef e = CGEventCreateScrollWheelEvent(NULL, kCGScrollEventUnitPixel, 1, by);
	CGEventSetLocation(e, CGPointMake(x, y));
	post(e, 0, pid);
}

void ax_letters(int pid, const UniChar *s, int n) {
	for (int i = 0, k; i < n; i += k) {
		k = n - i < 20 ? n - i : 20; // more in one go are cut
		if (i + k < n && CFStringIsSurrogateHighCharacter(s[i + k - 1])) k--;
		for (int down = 1; down >= 0; down--) {
			CGEventRef e = CGEventCreateKeyboardEvent(NULL, 0, down);
			CGEventKeyboardSetUnicodeString(e, k, s + i);
			post(e, 0, pid);
		}
	}
}

// The arrows and their like are marked as such by macOS itself, which stays.
void ax_key(int pid, int code, UniChar sign, CGEventFlags held) {
	for (int down = 1; down >= 0; down--) {
		CGEventRef e = CGEventCreateKeyboardEvent(NULL, code, down);
		if (sign) CGEventKeyboardSetUnicodeString(e, 1, &sign);
		post(e, held | (CGEventGetFlags(e) & (kCGEventFlagMaskSecondaryFn | kCGEventFlagMaskNumericPad)), pid);
	}
}

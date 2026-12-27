//go:build darwin

// zzkeys tells what becomes of keys that are sent to Chrome in several ways. A trial only.
package main

/*
#cgo CFLAGS: -x objective-c -fno-objc-arc -Wno-unused-function
#cgo LDFLAGS: -framework ApplicationServices -framework AppKit
#include "../../hands/ax.c"
#import <AppKit/AppKit.h>

static int hasName(AXUIElementRef el, CFStringRef want) {
	CFStringRef names[] = {kAXDescriptionAttribute, kAXTitleAttribute};
	for (int i = 0; i < 2; i++) {
		CFTypeRef v = ask(el, names[i]);
		int yes = v && CFGetTypeID(v) == CFStringGetTypeID() && CFEqual(v, want);
		if (v) CFRelease(v);
		if (yes) return 1;
	}
	return 0;
}

static AXUIElementRef findIn(AXUIElementRef el, CFStringRef want, int depth) {
	if (depth > 40) return NULL;
	CFTypeRef role = ask(el, kAXRoleAttribute);
	int box = role && (CFEqual(role, CFSTR("AXTextArea")) || CFEqual(role, CFSTR("AXTextField")));
	if (role) CFRelease(role);
	if (box && hasName(el, want)) return (AXUIElementRef)CFRetain(el);
	CFTypeRef kids = ask(el, kAXChildrenAttribute);
	AXUIElementRef got = NULL;
	if (kids && CFGetTypeID(kids) == CFArrayGetTypeID())
		for (CFIndex i = 0; !got && i < CFArrayGetCount(kids); i++) got = findIn((AXUIElementRef)CFArrayGetValueAtIndex(kids, i), want, depth + 1);
	if (kids) CFRelease(kids);
	return got;
}

static AXUIElementRef findBox(int pid, const char *want) {
	AXUIElementRef app = AXUIElementCreateApplication(pid);
	CFStringRef w = CFStringCreateWithCString(NULL, want, kCFStringEncodingUTF8);
	AXUIElementRef got = findIn(app, w, 0);
	CFRelease(w); CFRelease(app);
	return got;
}

static void state(int pid, AXUIElementRef el) {
	AXUIElementRef app = AXUIElementCreateApplication(pid);
	CFTypeRef f = ask(app, kAXFocusedUIElementAttribute), range = ask(el, kAXSelectedTextRangeAttribute), v = ask(el, kAXValueAttribute), front = ask(app, kAXFrontmostAttribute);
	CFRange r = {-9, -9};
	if (range && CFGetTypeID(range) == AXValueGetTypeID()) AXValueGetValue(range, kAXValueTypeCFRange, &r);
	char *held = v && CFGetTypeID(v) == CFStringGetTypeID() ? text(v) : NULL;
	printf("   told by macOS: it has the cursor %d, marked %ld,%ld, front %d, holds %s\n", f && CFEqual(f, el), r.location, r.length, isYes(front, -1), held ? held : "?");
	free(held);
	if (f) CFRelease(f); if (range) CFRelease(range); if (v) CFRelease(v); if (front) CFRelease(front);
	CFRelease(app);
	fflush(stdout);
}

static void toAll(const UniChar *s, int n) {
	for (int down = 1; down >= 0; down--) {
		CGEventRef e = CGEventCreateKeyboardEvent(NULL, 0, down);
		CGEventKeyboardSetUnicodeString(e, n, s);
		CGEventPost(kCGHIDEventTap, e);
		CFRelease(e);
	}
}

static void dump(AXUIElementRef el, int depth, int *left) {
	if (depth > 14 || (*left)-- <= 0) return;
	CFTypeRef role = ask(el, kAXRoleAttribute), d = ask(el, kAXDescriptionAttribute), t = ask(el, kAXTitleAttribute);
	char *a = role && CFGetTypeID(role) == CFStringGetTypeID() ? text(role) : NULL, *b = d && CFGetTypeID(d) == CFStringGetTypeID() ? text(d) : NULL, *c = t && CFGetTypeID(t) == CFStringGetTypeID() ? text(t) : NULL;
	printf("   %*s%s | %s | %s\n", depth, "", a ? a : "?", b ? b : "", c ? c : "");
	free(a); free(b); free(c);
	if (role) CFRelease(role); if (d) CFRelease(d); if (t) CFRelease(t);
	CFTypeRef kids = ask(el, kAXChildrenAttribute);
	if (kids && CFGetTypeID(kids) == CFArrayGetTypeID())
		for (CFIndex i = 0; i < CFArrayGetCount(kids); i++) dump((AXUIElementRef)CFArrayGetValueAtIndex(kids, i), depth + 1, left);
	if (kids) CFRelease(kids);
}
static void tellAll(int pid) {
	printf("allowed: %d\n", AXIsProcessTrusted());
	AXUIElementRef app = AXUIElementCreateApplication(pid);
	int left = 120;
	dump(app, 0, &left);
	CFRelease(app);
	fflush(stdout);
}

static void toFront(int pid) { [[NSRunningApplication runningApplicationWithProcessIdentifier:pid] activateWithOptions:NSApplicationActivateIgnoringOtherApps]; }
static int insert(AXUIElementRef el, const char *s) { return set(el, kAXSelectedTextAttribute, s); }
*/
import "C"

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode/utf16"
	"unsafe"
)

const page = `<!doctype html><meta charset=utf-8><title>Keys</title><input aria-label=Name><textarea aria-label=Plain>Dear Priya,</textarea>
%s<script>
const say=o=>navigator.sendBeacon('/log',JSON.stringify(o));
for (const t of ['keydown','beforeinput','input','focusin','focusout']) document.addEventListener(t,e=>say([t,e.key||e.data||'',e.inputType||'',e.target.ariaLabel||e.target.tagName,document.hasFocus()?'page has focus':'page has no focus'].join(' ')),true);
addEventListener('focus',()=>say('window focus')); addEventListener('blur',()=>say('window blur'));
document.addEventListener('selectionchange',()=>{const s=getSelection();say('selection '+(s.anchorNode?s.anchorNode.nodeName+' '+s.anchorOffset+' in '+((s.anchorNode.parentElement||{}).closest?.('[aria-label]')?.ariaLabel):'none'))});
say('loaded, '+(document.hasFocus()?'with focus':'without focus')+', '+document.visibilityState);
</script>`

func main() {
	var boxes strings.Builder
	for i := 1; i <= 14; i++ {
		fmt.Fprintf(&boxes, "<div contenteditable role=textbox aria-label=Mail%d>Dear <b>Priya</b>,</div>\n", i)
	}
	began := time.Now()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	go func() {
		_ = http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/log" {
				b, _ := io.ReadAll(r.Body)
				fmt.Printf("   %6d ms  page: %s\n", time.Since(began).Milliseconds(), b)
				return
			}
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, page, boxes.String())
		}))
	}()
	dir, _ := os.MkdirTemp("", "keys")
	defer os.RemoveAll(dir)
	c := exec.Command("/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "--user-data-dir="+dir, "--no-first-run", "--no-default-browser-check", "--disable-sync", "--use-mock-keychain", "http://"+l.Addr().String()+"/")
	if err := c.Start(); err != nil {
		panic(err)
	}
	defer func() { _ = c.Process.Kill(); _ = c.Wait() }()
	pid := C.int(c.Process.Pid)
	C.ax_patience(1.5)
	box := func(name string) C.AXUIElementRef {
		n := C.CString(name)
		defer C.free(unsafe.Pointer(n))
		for t := time.Now(); time.Since(t) < 40*time.Second; time.Sleep(200 * time.Millisecond) {
			C.ax_wake(pid, 1)
			if el := C.findBox(pid, n); el != 0 {
				return el
			}
		}
		fmt.Println("never found", name)
		C.tellAll(pid)
		os.Exit(1)
		return 0
	}
	front := func() string {
		a, _ := exec.Command("lsappinfo", "front").Output()
		b, _ := exec.Command("lsappinfo", "info", "-only", "name", strings.TrimSpace(string(a))).Output()
		return strings.TrimSpace(string(b))
	}
	letters := func(s string, each time.Duration) {
		for _, part := range func() []string {
			if each == 0 {
				return []string{s}
			}
			return strings.Split(s, "")
		}() {
			u := utf16.Encode([]rune(part))
			C.ax_letters(pid, (*C.UniChar)(unsafe.Pointer(&u[0])), C.int(len(u)))
			time.Sleep(each)
		}
	}
	end := func() { C.ax_key(pid, 125, 0, C.kCGEventFlagMaskCommand) }
	try := func(i int, what string, f func(C.AXUIElementRef)) {
		name := fmt.Sprintf("Mail%d", i)
		el := box(name)
		began = time.Now()
		fmt.Printf("== %d. %s (in front: %s)\n", i, what, front())
		began = time.Now()
		f(el)
		time.Sleep(1200 * time.Millisecond)
		C.state(pid, el)
	}
	ms := func(n int) { time.Sleep(time.Duration(n) * time.Millisecond) }
	fmt.Println("in front as it starts:", front())
	box("Mail1")
	ms(1500)
	fmt.Println("allowed:", C.AXIsProcessTrusted(), "in front:", front())
	mark := func(el C.AXUIElementRef) { fmt.Println("   cursor", C.ax_cursor(pid, el), "mark", C.ax_mark(el, 11, 0)) }
	try(1, "as it is: cursor, mark, cmd+down, letters", func(el C.AXUIElementRef) { mark(el); end(); letters(" one", 0) })
	try(2, "the same again", func(el C.AXUIElementRef) { mark(el); end(); letters(" two", 0) })
	try(3, "cursor alone, letters", func(el C.AXUIElementRef) { C.ax_cursor(pid, el); letters("three ", 0) })
	try(4, "cursor, 0.5 s, letters", func(el C.AXUIElementRef) { C.ax_cursor(pid, el); ms(500); letters("four ", 0) })
	try(5, "cursor, 0.5 s, cmd+down, 0.2 s, letters one by one", func(el C.AXUIElementRef) { C.ax_cursor(pid, el); ms(500); end(); ms(200); letters(" five", 20*time.Millisecond) })
	try(6, "cursor, put in by macOS where the cursor is", func(el C.AXUIElementRef) {
		C.ax_cursor(pid, el)
		s := C.CString("six ")
		fmt.Println("   said", C.insert(el, s))
	})
	try(7, "nothing but letters, the box before still has the cursor", func(C.AXUIElementRef) { letters("seven ", 0) })
	C.toFront(pid)
	ms(1000)
	try(8, "Chrome brought to the front: as it is", func(el C.AXUIElementRef) { mark(el); end(); letters(" eight", 0) })
	try(9, "in front: cursor, letters", func(el C.AXUIElementRef) { C.ax_cursor(pid, el); letters("nine ", 0) })
	try(10, "in front: cursor, 0.3 s, keys as from the keyboard", func(el C.AXUIElementRef) {
		C.ax_cursor(pid, el)
		ms(300)
		u := utf16.Encode([]rune("ten "))
		C.toAll((*C.UniChar)(unsafe.Pointer(&u[0])), C.int(len(u)))
	})
	_ = exec.Command("open", "-a", "Finder").Run()
	ms(1000)
	try(11, "the Finder in front again: as it is", func(el C.AXUIElementRef) { mark(el); end(); letters(" eleven", 0) })
	try(12, "cursor, letters", func(el C.AXUIElementRef) { C.ax_cursor(pid, el); letters("twelve ", 0) })
	try(13, "as it is, twice", func(el C.AXUIElementRef) { mark(el); end(); letters(" 13a", 0); ms(1500); mark(el); end(); letters(" 13b", 0) })
}

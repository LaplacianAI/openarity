//go:build darwin

package hands

/*
#include <stdio.h>
#include <unistd.h>
#include "ax.h"

static CFTypeRef zzask(AXUIElementRef el, CFStringRef what) {
	CFTypeRef v = NULL;
	return AXUIElementCopyAttributeValue(el, what, &v) == kAXErrorSuccess ? v : NULL;
}

static void zzkids(AXUIElementRef el, int depth) {
	CFTypeRef role = zzask(el, kAXRoleAttribute), sub = zzask(el, kAXSubroleAttribute), v = zzask(el, kAXValueAttribute), kids = zzask(el, kAXChildrenAttribute);
	CFStringRef s = CFStringCreateWithFormat(NULL, NULL, CFSTR("%*s%@ %@ = %@ (%ld kids)"), depth * 2 + 1, "", role, sub, v, kids ? CFArrayGetCount(kids) : -1);
	char b[2000] = "";
	CFStringGetCString(s, b, sizeof b, kCFStringEncodingUTF8);
	for (char *c = b; *c; c++) if (*c == '\n') *c = '|';
	fprintf(stderr, "%s\n", b);
	for (CFIndex i = 0; kids && depth < 7 && i < CFArrayGetCount(kids); i++) zzkids((AXUIElementRef)CFArrayGetValueAtIndex(kids, i), depth + 1);
}

static void zztells(AXUIElementRef el) {
	CFArrayRef names = NULL;
	AXUIElementCopyAttributeNames(el, &names);
	for (CFIndex i = 0; names && i < CFArrayGetCount(names); i++) {
		CFStringRef n = CFArrayGetValueAtIndex(names, i);
		Boolean set = false;
		AXUIElementIsAttributeSettable(el, n, &set);
		char b[200] = "";
		CFStringGetCString(n, b, sizeof b, kCFStringEncodingUTF8);
		fprintf(stderr, "%s%s ", b, set ? "*" : "");
	}
	CFArrayRef par = NULL;
	AXUIElementCopyParameterizedAttributeNames(el, &par);
	fprintf(stderr, "\n  asked with: ");
	for (CFIndex i = 0; par && i < CFArrayGetCount(par); i++) {
		char b[200] = "";
		CFStringGetCString(CFArrayGetValueAtIndex(par, i), b, sizeof b, kCFStringEncodingUTF8);
		fprintf(stderr, "%s ", b);
	}
	fprintf(stderr, "\n");
}

static double zzcursor(int pid, AXUIElementRef field) {
	double began = CFAbsoluteTimeGetCurrent();
	AXUIElementSetAttributeValue(field, kAXFocusedAttribute, kCFBooleanTrue);
	AXUIElementRef app = AXUIElementCreateApplication(pid);
	for (;;) {
		CFTypeRef now = zzask(app, kAXFocusedUIElementAttribute);
		double took = CFAbsoluteTimeGetCurrent() - began;
		if ((now && CFEqual(now, field)) || took > 3) return took;
		usleep(1000);
	}
}

static double zzmark(AXUIElementRef field, long from, long count) {
	double began = CFAbsoluteTimeGetCurrent();
	CFRange r = {from, count}, now = {-1, -1};
	AXValueRef v = AXValueCreate(kAXValueTypeCFRange, &r);
	int e = AXUIElementSetAttributeValue(field, kAXSelectedTextRangeAttribute, v);
	for (;;) {
		CFTypeRef is = zzask(field, kAXSelectedTextRangeAttribute);
		if (is) AXValueGetValue(is, kAXValueTypeCFRange, &now);
		double took = CFAbsoluteTimeGetCurrent() - began;
		if ((now.location == from && now.length == count) || took > 1) { fprintf(stderr, "  mark: error %d, now %ld+%ld\n", e, now.location, now.length); return took; }
		usleep(1000);
	}
}
*/
import "C"

import (
	"context"
	"fmt"
	"os"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

func ZZ(h *Hands, ctx context.Context, app act.App, it screen.Item, from, count int) {
	_ = work(ctx, it, func(el C.AXUIElementRef) error {
		fmt.Fprintf(os.Stderr, "== %s holds %q; styled %d; length %d\n", it.Label(), it.Lines, int(C.ax_styled(el)), int(C.ax_length(el)))
		C.zzkids(el, 0)
		C.zztells(el)
		fmt.Fprintf(os.Stderr, "  the cursor is there after %.0f ms\n", 1000*float64(C.zzcursor(C.int(app.PID), el)))
		fmt.Fprintf(os.Stderr, "  marked after %.0f ms\n", 1000*float64(C.zzmark(el, C.long(from), C.long(count))))
		return nil
	})
}

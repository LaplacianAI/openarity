//go:build darwin

#ifndef WINDOW_H
#define WINDOW_H

#include <CoreGraphics/CoreGraphics.h>
#include <stdint.h>

// window_item is an item of a pretend program, to be drawn.
typedef struct {
	char *kind, *name, *value, *hint;
	char *html; // of a page, all that is in it but what its boxes hold
	int parent, state, enabled;
} window_item;

enum { WINDOW_PRESSED, WINDOW_OPENED, WINDOW_WROTE, WINDOW_ENTERED, WINDOW_CHOSE, WINDOW_KEYS };

void window_loop(int seen);
void window_end(void);
void window_first(uintptr_t what); // has windowFirst(what) called on the first thread

// Those below are called there. No items close the window.
void window_show(const window_item *items, int n);
void window_menus(const window_item *items, int n);

CGPoint window_pointer(void);
void window_nudge(void); // the mouse, as the person does

// window_held is how many pieces of memory this process holds that Go does not
// know of.
long window_held(void);

#endif

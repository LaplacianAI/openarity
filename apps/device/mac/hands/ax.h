//go:build darwin

// The calls to macOS Accessibility. Nothing is decided here, and all of them
// are made on the first thread (hands.go).
#ifndef HANDS_AX_H
#define HANDS_AX_H

#include <ApplicationServices/ApplicationServices.h>

// ax_item is one thing in a window or a menu, as its app tells of it. What it
// does not tell is NULL.
typedef struct {
	AXUIElementRef el; // held until ax_free
	char *role, *subrole, *name, *value, *hint, *to;
	double x, y, w, h;
	int parent;
	int enabled, focused;
	int on;         // a tick or a choice: 1 on, 0 off, -1 neither
	int page;       // which of them is the web page it stands in, or -1
	int idle;       // a row of one that is only laid out as such
	int code, mods; // of a command: the key with no sign of its own, and those held with it
} ax_item;

typedef struct {
	ax_item *list;
	int n, room;
	int error;        // an AXError, or 0. No error and no items is no window
	int cut;          // there is more than could be read in the time
	double until;     // when that is over
	CFTypeRef cursor; // what has the cursor
} ax_items;

ax_items ax_window(int pid, double most);
ax_items ax_menus(int pid, double most, int every);
ax_items ax_again(AXUIElementRef el);
void ax_free(ax_items all);
int ax_shown(ax_items all, int at); // 0, or an AXError
int ax_answers(AXUIElementRef el);  // the same

// Those that give a number give an AXError, 0 for none.
void ax_patience(float seconds);
void ax_ask(void);
int ax_wake(int pid, int on);

int ax_press(AXUIElementRef el);
int ax_pick(AXUIElementRef row);
int ax_open(AXUIElementRef el);
int ax_confirms(AXUIElementRef field); // 1 or 0
int ax_confirm(AXUIElementRef field);
int ax_cursor(int pid, AXUIElementRef field, double most); // so many seconds
int ax_put(AXUIElementRef field, const char *text);
long ax_length(AXUIElementRef field); // as macOS counts, or -1
int ax_mark(AXUIElementRef field, long from, long count);
int ax_replace(AXUIElementRef field, const char *text);
int ax_operates(AXUIElementRef page); // 1 or 0
int ax_operate(AXUIElementRef page, const char *text, int marked);
int ax_parts(AXUIElementRef field, int adds); // 1 or 0
int ax_formatted(AXUIElementRef field);       // 1 or 0
int ax_page_by(AXUIElementRef area, int up);

char *ax_marked(AXUIElementRef field); // what is marked in it, or NULL
char *ax_address(AXUIElementRef page);
int ax_loaded(AXUIElementRef page); // 1 or 0, or -1 where it does not say
char *ax_words(AXUIElementRef page);

// As the person's own mouse and keys do, for what takes nothing else. Keys go to
// one app, and a click only where the thing itself is on top: 1 is that it is not.
int ax_click(int pid, AXUIElementRef what, double x, double y, int times);
int ax_turns(int pid, double x, double y); // 1 or 0
void ax_wheel(int pid, double x, double y, int by);
void ax_letters(int pid, const UniChar *s, int n);
void ax_key(int pid, int code, UniChar sign, CGEventFlags held);

#endif

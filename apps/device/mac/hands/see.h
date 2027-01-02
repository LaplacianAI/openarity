//go:build darwin

// The calls to macOS for a picture of one window, and for the mouse.
#ifndef HANDS_SEE_H
#define HANDS_SEE_H

#include <ApplicationServices/ApplicationServices.h>
#include <stdbool.h>
#include <stdint.h>

typedef struct {
	uint8_t *dots; // four bytes a dot, red first, a line after the other. NULL is none
	int wide, high;
	double x, y, w, h; // where the window is, in points from the top left of the screen
	uint32_t window;
	bool bars; // it has bars at its top that are windows of their own
	int error; // see_none and the like, or macOS's own
} see_picture;

enum { see_no_leave = -1, see_no_window = -2, see_too_late = -3 };

// see_window is the front window of a program as it looks, in as many dots as seeFits says. It waits
// for macOS, for so many seconds at most, and is no call for the first thread.
see_picture see_window(int pid, double seconds, uintptr_t wanted); // which of them seePick knows by that
int see_allowed(void);
char *see_title(int pid, CGRect *at); // of that window, or NULL where macOS tells none without leave
uint32_t see_whose(CGPoint at); // the window that a click there is for, or 0
int see_covers(uint32_t window, CGPoint at, CGPoint to); // the program whose window lies on top of that one at a place, or else at the other. 0 is none, or macOS does not tell
void see_ask(void);

enum { mouse_click = 1, mouse_right, mouse_hover, mouse_drag, mouse_wheel };

// mouse_does does one of these in a window, and puts the pointer back, unless they moved it. 0 is done,
// and 1 that another window is on top there, also one of the same program, so that nothing was. times is of clicks, by how far a wheel turns.
int mouse_does(uint32_t window, int what, CGPoint at, CGPoint to, int times, int by);
// A drag along some places is made of parts, so that it can end between any two. mouse_down begins it, with
// 1 where another window is on top at the place, so that nothing was done. mouse_on goes on to the next
// place, with 1 for the same and 2 where they have the mouse by now, and has not gone there then.
// mouse_up lets go where it came to, whatever happened, and tells whether they have the mouse by now. holds
// is that it rests at both ends, as for something that is dropped there. The pointer stays where the line
// ends: mouse_goes puts it back.
int mouse_down(uint32_t window, CGPoint at, bool holds);
int mouse_on(uint32_t window, CGPoint from, CGPoint to);
bool mouse_up(CGPoint at, bool holds);
CGPoint mouse_at(void);
void mouse_goes(CGPoint at);
// mouse_rests is for how many seconds the person has touched neither mouse nor keys, and none while
// they hold a button. All of these are for the first thread alone. What was done by them, or with
// keys of ours, does not count.
double mouse_rests(void);
void mouse_ours(void); // an event of ours is about to be sent

#endif

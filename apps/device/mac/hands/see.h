//go:build darwin

// The calls to macOS for a picture of one window, and for the mouse.
#ifndef HANDS_SEE_H
#define HANDS_SEE_H

#include <ApplicationServices/ApplicationServices.h>

typedef struct {
	uint8_t *dots; // four bytes a dot, red first, a line after the other. NULL is none
	int wide, high;
	double x, y, w, h; // where the window is, in points from the top left of the screen
	uint32_t window;
	int error; // see_none and the like, or macOS's own
} see_picture;

enum { see_no_leave = -1, see_no_window = -2, see_too_late = -3 };

// see_window is the front window of a program as it looks, in as many dots as seeFits says. It waits
// for macOS, for so many seconds at most, and is no call for the first thread.
see_picture see_window(int pid, double seconds);
int see_allowed(void);
int see_whose(CGPoint at); // the program that a click there is for, or 0
void see_ask(void);

enum { mouse_click = 1, mouse_right, mouse_hover, mouse_drag, mouse_wheel };

// mouse_does does one of these, and puts the pointer back. 0 is done, and 1 that another program is
// on top there, so that nothing was. times is of clicks, by how far a wheel turns.
int mouse_does(int pid, int what, CGPoint at, CGPoint to, int times, int by);
// mouse_rests is for how many seconds the person has touched neither mouse nor keys. What was done by
// mouse_does or with keys of ours does not count.
double mouse_rests(void);
void mouse_ours(void); // an event of ours is about to be sent

#endif

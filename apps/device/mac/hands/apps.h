//go:build darwin

// The calls to macOS about apps, and its loop on the first thread.
#ifndef HANDS_APPS_H
#define HANDS_APPS_H

#include <ApplicationServices/ApplicationServices.h>
#include <stdint.h>

// apps_loop is macOS's own loop, until apps_end. What is in front is known only
// while it runs.
void apps_loop(void);
void apps_end(void);
void apps_first(uintptr_t what); // has handsFirst(what) called on the first thread

typedef struct {
	int pid;
	char *name, *id, *path; // NULL for one that is no app of its own
} apps_app;

apps_app apps_front(int passing);
apps_app apps_of(int pid);
int apps_running(int *pids, int most); // those that people work in, how many there are

int apps_browses(const char *path); // whether it opens web addresses
char *apps_browser(void);           // the one the person uses
char *apps_name(const char *path);  // as macOS shows it
char *apps_id(const char *path);

// Each has handsOpened(what, pid, why) called when it is over. why is NULL when it went well.
void apps_open(const char *path, uintptr_t what);
void apps_browse(const char *address, const char *path, uintptr_t what);

// apps_key is the key that writes a sign on this keyboard, or -1.
int apps_key(UniChar sign);

#endif

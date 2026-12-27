// The app that macOS gives the leave to. It only starts the program that lies beside
// it, with what it was given to say, and ends with it. So that program can be built
// anew and macOS does not ask again.
#import <AppKit/AppKit.h>
#include <spawn.h>
#include <sys/event.h>
#include <sys/wait.h>
extern char **environ;

int main(int n, char **said) {
	@autoreleasepool {
		NSString *home = [NSHomeDirectory() stringByAppendingPathComponent:@"Library/Application Support/Openarity/build"];
		NSString *path = [home stringByAppendingPathComponent:@"openarity"];
		if (![NSFileManager.defaultManager isExecutableFileAtPath:path]) {
			NSAlert *a = [NSAlert new];
			a.messageText = @"Openarity is not built yet";
			a.informativeText = [@"There is no program at " stringByAppendingString:path];
			[a runModal];
			return 1;
		}
		char **args = calloc(n + 1, sizeof(char *));
		args[0] = strdup(path.fileSystemRepresentation);
		for (int i = 1; i < n; i++) args[i] = said[i];
		setenv("OPENARITY_STARTER", [NSString stringWithFormat:@"%d", getpid()].UTF8String, 1); // whoever is gone, it goes too
		pid_t child = 0;
		int e = posix_spawn(&child, args[0], NULL, NULL, args, environ);
		if (e) { fprintf(stderr, "it does not start: %s\n", strerror(e)); return 1; }
		int queue = kqueue(), status = 0;
		struct kevent what[3];
		signal(SIGTERM, SIG_IGN); signal(SIGINT, SIG_IGN);
		EV_SET(&what[0], child, EVFILT_PROC, EV_ADD, NOTE_EXIT, 0, NULL);
		EV_SET(&what[1], SIGTERM, EVFILT_SIGNAL, EV_ADD, 0, 0, NULL);
		EV_SET(&what[2], SIGINT, EVFILT_SIGNAL, EV_ADD, 0, 0, NULL);
		if (kevent(queue, what, 3, NULL, 0, NULL) < 0) { waitpid(child, &status, 0); return WEXITSTATUS(status); }
		for (struct kevent got; ; ) {
			if (kevent(queue, NULL, 0, &got, 1, NULL) < 1) continue;
			if (got.filter == EVFILT_SIGNAL) { kill(child, (int)got.ident); continue; }
			waitpid(child, &status, 0);
			return WIFEXITED(status) ? WEXITSTATUS(status) : 1;
		}
	}
}

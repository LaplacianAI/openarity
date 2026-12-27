// Another app that has ⌥ space, and says each time that it got it.
#import <AppKit/AppKit.h>
#import <Carbon/Carbon.h>
static OSStatus got(EventHandlerCallRef c, EventRef e, void *d) { printf("got it\n"); fflush(stdout); return noErr; }
int main(void) { @autoreleasepool {
	[NSApplication sharedApplication]; [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
	EventTypeSpec kind = {kEventClassKeyboard, kEventHotKeyPressed}; InstallApplicationEventHandler(got, 1, &kind, NULL, NULL);
	EventHotKeyRef hot; EventHotKeyID id = {'othr', 1};
	printf("status %d\n", (int)RegisterEventHotKey(kVK_Space, optionKey, id, GetApplicationEventTarget(), 0, &hot)); fflush(stdout);
	[NSApp run];
}}

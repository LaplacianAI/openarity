//go:build darwin

#import <AudioToolbox/AudioToolbox.h>
#import <Foundation/Foundation.h>
#import <stdatomic.h>
#include "_cgo_export.h"

// OALoud is something that is played.
@interface OALoud : NSObject {
@public
	uintptr_t h;
	AudioQueueRef queue;
	_Atomic bool held, some, ended; // it is silent for now; there is something to play; and that is all of it
}
@end
@implementation OALoud
@end

static void played(void *loud, AudioQueueRef queue, AudioQueueBufferRef b) { AudioQueueFreeBuffer(queue, b); }

static void loudRuns(void *loud, AudioQueueRef queue, AudioQueuePropertyID id) {
	UInt32 on = 1, size = sizeof on;
	if (!AudioQueueGetProperty(queue, kAudioQueueProperty_IsRunning, &on, &size) && !on) loudOver(((__bridge OALoud *)loud)->h);
}

int loud_start(uintptr_t h, double rate, void **out) {
	OALoud *l = [OALoud new];
	l->h = h;
	AudioStreamBasicDescription as = {rate, kAudioFormatLinearPCM, kAudioFormatFlagIsSignedInteger | kAudioFormatFlagIsPacked, 2, 1, 2, 1, 16, 0};
	OSStatus e = AudioQueueNewOutput(&as, played, (__bridge void *)l, NULL, NULL, 0, &l->queue);
	if (e) return e;
	AudioQueueAddPropertyListener(l->queue, kAudioQueueProperty_IsRunning, loudRuns, (__bridge void *)l);
	*out = (void *)CFBridgingRetain(l);
	return 0;
}

// goes has it play what there is, unless it is to be silent. That may be said at any moment, so
// it is looked at again.
static OSStatus goes(OALoud *l) {
	if (l->held || !l->some) return 0;
	OSStatus e = AudioQueueStart(l->queue, NULL);
	if (l->ended) AudioQueueStop(l->queue, false);
	if (l->held) AudioQueuePause(l->queue);
	return e;
}

int loud_put(void *loud, const void *sound, int n) {
	OALoud *l = (__bridge OALoud *)loud;
	AudioQueueBufferRef b;
	OSStatus e = AudioQueueAllocateBuffer(l->queue, n, &b);
	if (e) return e;
	memcpy(b->mAudioData, sound, n);
	b->mAudioDataByteSize = n;
	if ((e = AudioQueueEnqueueBuffer(l->queue, b, 0, NULL))) return e;
	l->some = true;
	return goes(l);
}

// orOver is that it is over where it cannot go on: whoever waits for its end would for ever.
static void orOver(OALoud *l, OSStatus e) {
	if (e) loudOver(l->h);
}

void loud_end(void *loud) {
	OALoud *l = (__bridge OALoud *)loud;
	l->ended = true;
	orOver(l, goes(l));
}

void loud_holds(void *loud, int yes) {
	OALoud *l = (__bridge OALoud *)loud;
	l->held = yes;
	if (yes) AudioQueuePause(l->queue); else orOver(l, goes(l));
}

void loud_stop(void *loud) {
	OALoud *l = CFBridgingRelease(loud);
	AudioQueueRemovePropertyListener(l->queue, kAudioQueueProperty_IsRunning, loudRuns, (__bridge void *)l);
	AudioQueueStop(l->queue, true);
	AudioQueueDispose(l->queue, true);
}

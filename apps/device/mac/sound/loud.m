//go:build darwin

#import <AudioToolbox/AudioToolbox.h>
#import <Foundation/Foundation.h>
#include "_cgo_export.h"

// OALoud is something that is played.
@interface OALoud : NSObject {
@public
	uintptr_t h;
	AudioQueueRef queue;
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

int loud_put(void *loud, const void *sound, int n) {
	OALoud *l = (__bridge OALoud *)loud;
	AudioQueueBufferRef b;
	OSStatus e = AudioQueueAllocateBuffer(l->queue, n, &b);
	if (e) return e;
	memcpy(b->mAudioData, sound, n);
	b->mAudioDataByteSize = n;
	if ((e = AudioQueueEnqueueBuffer(l->queue, b, 0, NULL))) return e;
	return AudioQueueStart(l->queue, NULL);
}

void loud_soft(void *loud, int yes) {
	OALoud *l = (__bridge OALoud *)loud;
	AudioQueueSetParameter(l->queue, kAudioQueueParam_VolumeRampTime, 0.05);
	AudioQueueSetParameter(l->queue, kAudioQueueParam_Volume, yes ? 0.15 : 1);
}

void loud_end(void *loud) { AudioQueueStop(((__bridge OALoud *)loud)->queue, false); }

void loud_stop(void *loud) {
	OALoud *l = CFBridgingRelease(loud);
	AudioQueueRemovePropertyListener(l->queue, kAudioQueueProperty_IsRunning, loudRuns, (__bridge void *)l);
	AudioQueueStop(l->queue, true);
	AudioQueueDispose(l->queue, true);
}

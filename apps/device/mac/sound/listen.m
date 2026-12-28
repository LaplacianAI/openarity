//go:build darwin

#import <AVFoundation/AVFoundation.h>
#import <AudioToolbox/AudioToolbox.h>
#include "_cgo_export.h"
#include "mic.h"

int mic_may(void) {
	switch ([AVCaptureDevice authorizationStatusForMediaType:AVMediaTypeAudio]) {
	case AVAuthorizationStatusAuthorized:
		return 1;
	case AVAuthorizationStatusNotDetermined:
		return 0;
	default:
		return 2;
	}
}

void mic_ask(uintptr_t h) {
	[AVCaptureDevice requestAccessForMediaType:AVMediaTypeAudio completionHandler:^(BOOL yes) { micAsked(h, yes); }];
}

@implementation OAMic
@end

static void heard(void *mic, AudioQueueRef queue, AudioQueueBufferRef b, const AudioTimeStamp *at, UInt32 n, const AudioStreamPacketDescription *d) {
	if (b->mAudioDataByteSize) micHeard(((__bridge OAMic *)mic)->h, b->mAudioData, (int)b->mAudioDataByteSize);
	AudioQueueEnqueueBuffer(queue, b, 0, NULL);
}

static void runs(void *mic, AudioQueueRef queue, AudioQueuePropertyID id) {
	UInt32 on = 1, size = sizeof on;
	if (!AudioQueueGetProperty(queue, kAudioQueueProperty_IsRunning, &on, &size) && !on) micChanged(((__bridge OAMic *)mic)->h);
}

static OSStatus plain(OAMic *m) {
	enum { piece = rate / 50 * 2, pieces = 10 };
	OSStatus e = AudioQueueNewInput(&as, heard, (__bridge void *)m, NULL, NULL, 0, &m->queue);
	if (e) return e;
	for (int i = 0; i < pieces && !e; i++) {
		AudioQueueBufferRef b;
		if (!(e = AudioQueueAllocateBuffer(m->queue, piece, &b))) e = AudioQueueEnqueueBuffer(m->queue, b, 0, NULL);
	}
	if (!e) e = AudioQueueStart(m->queue, NULL);
	if (e) {
		AudioQueueDispose(m->queue, true);
		return e;
	}
	AudioQueueAddPropertyListener(m->queue, kAudioQueueProperty_IsRunning, runs, (__bridge void *)m);
	m->news = dispatch_queue_create("openarity.microphone", DISPATCH_QUEUE_SERIAL);
	uintptr_t h = m->h;
	m->changed = ^(UInt32 n, const AudioObjectPropertyAddress *what) { micChanged(h); };
	AudioObjectAddPropertyListenerBlock(kAudioObjectSystemObject, &input, m->news, m->changed);
	return 0;
}

int mic_start(uintptr_t h, int byItself, void **out) {
	@autoreleasepool {
		OAMic *m = [OAMic new];
		m->h = h;
		OSStatus e = byItself ? callStarts(m) : plain(m);
		if (!e) *out = (void *)CFBridgingRetain(m);
		return e;
	}
}

void mic_stop(void *mic) {
	@autoreleasepool {
		OAMic *m = CFBridgingRelease(mic);
		if (!m->queue) return callStops(m);
		AudioObjectRemovePropertyListenerBlock(kAudioObjectSystemObject, &input, m->news, m->changed);
		dispatch_sync(m->news, ^{}); // one that was called already is over then
		AudioQueueRemovePropertyListener(m->queue, kAudioQueueProperty_IsRunning, runs, (__bridge void *)m);
		AudioQueueStop(m->queue, true);
		AudioQueueDispose(m->queue, true);
	}
}

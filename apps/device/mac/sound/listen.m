//go:build darwin

#import <AVFoundation/AVFoundation.h>
#import <AudioToolbox/AudioToolbox.h>
#include "_cgo_export.h"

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

@interface OAMic : NSObject {
@public
	uintptr_t h;
	AudioQueueRef queue;
	dispatch_queue_t news;
	AudioObjectPropertyListenerBlock chosen;
}
@end
@implementation OAMic
@end

static const AudioObjectPropertyAddress theChosen = {kAudioHardwarePropertyDefaultInputDevice, kAudioObjectPropertyScopeGlobal, kAudioObjectPropertyElementMain};

static void heard(void *mic, AudioQueueRef queue, AudioQueueBufferRef b, const AudioTimeStamp *at, UInt32 n, const AudioStreamPacketDescription *d) {
	if (b->mAudioDataByteSize) micHeard(((__bridge OAMic *)mic)->h, b->mAudioData, (int)b->mAudioDataByteSize);
	AudioQueueEnqueueBuffer(queue, b, 0, NULL);
}

static void runs(void *mic, AudioQueueRef queue, AudioQueuePropertyID id) {
	UInt32 on = 1, size = sizeof on;
	if (!AudioQueueGetProperty(queue, kAudioQueueProperty_IsRunning, &on, &size) && !on) micChanged(((__bridge OAMic *)mic)->h);
}

int mic_start(uintptr_t h, void **out) {
	enum { rate = 16000, piece = rate / 50 * 2, pieces = 10 };
	OAMic *m = [OAMic new];
	m->h = h;
	AudioStreamBasicDescription as = {rate, kAudioFormatLinearPCM, kAudioFormatFlagIsSignedInteger | kAudioFormatFlagIsPacked, 2, 1, 2, 1, 16, 0};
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
	m->chosen = ^(UInt32 n, const AudioObjectPropertyAddress *what) { micChanged(h); };
	AudioObjectAddPropertyListenerBlock(kAudioObjectSystemObject, &theChosen, m->news, m->chosen);
	*out = (void *)CFBridgingRetain(m);
	return 0;
}

void mic_stop(void *mic) {
	OAMic *m = CFBridgingRelease(mic);
	AudioObjectRemovePropertyListenerBlock(kAudioObjectSystemObject, &theChosen, m->news, m->chosen);
	dispatch_sync(m->news, ^{}); // one that was called already is over then
	AudioQueueRemovePropertyListener(m->queue, kAudioQueueProperty_IsRunning, runs, (__bridge void *)m);
	AudioQueueStop(m->queue, true);
	AudioQueueDispose(m->queue, true);
}

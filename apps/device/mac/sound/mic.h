#import <AudioToolbox/AudioToolbox.h>
#import <Foundation/Foundation.h>

// OAMic is a microphone that is on: by a queue, or, where it leaves out what this Mac plays,
// by the call.
@interface OAMic : NSObject {
@public
	uintptr_t h;
	AudioQueueRef queue; // none where it is the call
	dispatch_queue_t news;
	AudioObjectPropertyListenerBlock changed;
}
@end

enum { rate = 16000 };

static const AudioStreamBasicDescription as = {rate, kAudioFormatLinearPCM, kAudioFormatFlagIsSignedInteger | kAudioFormatFlagIsPacked, 2, 1, 2, 1, 16, 0};
static const AudioObjectPropertyAddress input = {kAudioHardwarePropertyDefaultInputDevice, kAudioObjectPropertyScopeGlobal, kAudioObjectPropertyElementMain};

// callStarts has the call listen for a microphone (call.m), and callStops is that it need not any
// more. After that neither micHeard nor micChanged is called for it.
OSStatus callStarts(OAMic *m);
void callStops(OAMic *m);

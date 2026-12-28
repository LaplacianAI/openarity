//go:build darwin

#import <AVFoundation/AVFoundation.h>
#import <AudioToolbox/AudioToolbox.h>
#import <stdatomic.h>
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
@implementation OAMic
@end

enum { rate = 16000 };

static const AudioStreamBasicDescription as = {rate, kAudioFormatLinearPCM, kAudioFormatFlagIsSignedInteger | kAudioFormatFlagIsPacked, 2, 1, 2, 1, 16, 0};
static const AudioObjectPropertyAddress input = {kAudioHardwarePropertyDefaultInputDevice, kAudioObjectPropertyScopeGlobal, kAudioObjectPropertyElementMain};
static const AudioObjectPropertyAddress output = {kAudioHardwarePropertyDefaultOutputDevice, kAudioObjectPropertyScopeGlobal, kAudioObjectPropertyElementMain};

// chosen is what is chosen in macOS, to hear them by or to be heard by.
static AudioObjectID chosen(const AudioObjectPropertyAddress *which) {
	AudioObjectID is = kAudioObjectUnknown;
	UInt32 size = sizeof is;
	AudioObjectGetPropertyData(kAudioObjectSystemObject, which, 0, NULL, &size, &is);
	return is;
}

// aPart is one of several devices that are chosen as one, or the device itself. All of them
// play the same, and a call takes no more than one.
static AudioObjectID aPart(AudioObjectID device) {
	static const AudioObjectPropertyAddress parts = {kAudioAggregateDevicePropertyActiveSubDeviceList, kAudioObjectPropertyScopeGlobal, kAudioObjectPropertyElementMain};
	AudioObjectID all[32];
	UInt32 size = sizeof all;
	if (!AudioObjectHasProperty(device, &parts) || AudioObjectGetPropertyData(device, &parts, 0, NULL, &size, all) || size < sizeof *all) return device;
	return all[0];
}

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

// The call is the unit that macOS has for calls: it hears without what this Mac plays. No
// microphone hears anything for half a second as one is made, nor for two as it is let go. So
// it is kept, and stopped while nobody listens by it: then the microphone is off.
enum { room = 1 << 16, most = 1 << 12 }; // four seconds, and what comes at once
static struct {
	AudioUnit unit;
	AudioObjectID in, out; // what it was made for
	int16_t sound[room];
	_Atomic uint32_t heard; // how many samples, in all
	uint32_t gave;          // how many of them were handed on
	uint32_t before;        // how many there were as somebody began to listen,
	CFAbsoluteTime since;   // which was then
	dispatch_source_t more;
} call;
static dispatch_queue_t gives; // where they are handed on
static OAMic *by;              // who listens by it, on that queue

// AudioDeviceDuck is how loud everybody else is by some device. macOS turns them down for as
// long as there is a call, and this undoes that, as it does in Chrome. Apple does not document
// it. Where it is gone one day they are a little less loud.
extern OSStatus AudioDeviceDuck(AudioObjectID device, Float32 loud, const AudioTimeStamp *from, Float32 seconds) __attribute__((weak_import));

static void othersAreLoud(void) {
	if (AudioDeviceDuck) AudioDeviceDuck(aPart(call.out), 1, NULL, 0.1);
}

// callHears is called on a thread that must not wait.
static OSStatus callHears(void *none, AudioUnitRenderActionFlags *flags, const AudioTimeStamp *at, UInt32 bus, UInt32 n, AudioBufferList *nothing) {
	int16_t piece[most];
	if (n > most) return kAudioUnitErr_TooManyFramesToProcess;
	AudioBufferList b = {1, {{1, n * 2, piece}}};
	OSStatus e = AudioUnitRender(call.unit, flags, at, bus, n, &b);
	if (e) return e;
	uint32_t from = atomic_load_explicit(&call.heard, memory_order_relaxed);
	for (UInt32 i = 0; i < n; i++) call.sound[(from + i) % room] = piece[i];
	atomic_store_explicit(&call.heard, from + n, memory_order_release);
	dispatch_source_merge_data(call.more, 1);
	return 0;
}

// callSays has the call say nothing: what this Mac says is played beside it.
static OSStatus callSays(void *none, AudioUnitRenderActionFlags *flags, const AudioTimeStamp *at, UInt32 bus, UInt32 n, AudioBufferList *b) {
	for (UInt32 i = 0; i < b->mNumberBuffers; i++) memset(b->mBuffers[i].mData, 0, b->mBuffers[i].mDataByteSize);
	*flags |= kAudioUnitRenderAction_OutputIsSilence;
	return 0;
}

static void callGives(void) {
	uint32_t to = atomic_load_explicit(&call.heard, memory_order_acquire);
	for (uint32_t n; (n = MIN(to - call.gave, room - call.gave % room)); call.gave += n)
		if (by) micHeard(by->h, call.sound + call.gave % room, (int)n * 2);
}

static BOOL callFits(void) { return call.unit && call.in == chosen(&input) && call.out == chosen(&output); }

static void letGo(void) {
	if (!call.unit) return;
	AudioOutputUnitStop(call.unit);
	AudioUnitUninitialize(call.unit);
	AudioComponentInstanceDispose(call.unit);
	call.unit = NULL;
}

// callLooks looks whether the call goes on as it was. Who listens by it is told where it does
// not. Where nobody does it is let go once another device is chosen: others would be turned
// down there.
static void callLooks(void) {
	dispatch_async(dispatch_get_global_queue(QOS_CLASS_UTILITY, 0), ^{ // which may wait until it began
		@synchronized(OAMic.class) {
			if (!call.unit) return;
			UInt32 on = 0, size = sizeof on;
			AudioUnitGetProperty(call.unit, kAudioOutputUnitProperty_IsRunning, kAudioUnitScope_Global, 0, &on, &size);
			__block BOOL used = NO;
			fprintf(stderr, "ZZ %.3f looks: on %d, in %u is %u, out %u is %u, by %p\n", CFAbsoluteTimeGetCurrent(), (int)on, call.in, chosen(&input), call.out, chosen(&output), by);
			dispatch_sync(gives, ^{
				used = by != nil;
				if (used && (!on || !callFits())) micChanged(by->h);
			});
			if (!used && !callFits()) letGo();
		}
	});
}

static void callRuns(void *none, AudioUnit unit, AudioUnitPropertyID id, AudioUnitScope scope, AudioUnitElement element) { UInt32 on = 9, size = sizeof on; AudioUnitGetProperty(unit, id, scope, element, &on, &size); fprintf(stderr, "ZZ %.3f runs told: scope %u element %u on %u\n", CFAbsoluteTimeGetCurrent(), scope, element, on); callLooks(); }

#define ZZ(n, x) ({ double t0_ = CFAbsoluteTimeGetCurrent(); OSStatus e_ = (x); fprintf(stderr, "ZZ step %d: %d, %.0f ms\n", n, (int)e_, (CFAbsoluteTimeGetCurrent() - t0_) * 1000); e_; })
static OSStatus made(void) {
	if (callFits()) return 0;
	letGo();
	static dispatch_once_t once;
	dispatch_once(&once, ^{
		gives = dispatch_queue_create("openarity.call", DISPATCH_QUEUE_SERIAL);
		call.more = dispatch_source_create(DISPATCH_SOURCE_TYPE_DATA_ADD, 0, 0, gives);
		dispatch_source_set_event_handler(call.more, ^{ callGives(); });
		dispatch_activate(call.more);
		AudioObjectPropertyListenerBlock changes = ^(UInt32 n, const AudioObjectPropertyAddress *what) { fprintf(stderr, "ZZ %.3f chosen told\n", CFAbsoluteTimeGetCurrent()); callLooks(); };
		AudioObjectAddPropertyListenerBlock(kAudioObjectSystemObject, &input, gives, changes);
		AudioObjectAddPropertyListenerBlock(kAudioObjectSystemObject, &output, gives, changes);
	});
	call.in = chosen(&input);
	call.out = chosen(&output);
	AudioComponentDescription is = {kAudioUnitType_Output, kAudioUnitSubType_VoiceProcessingIO, kAudioUnitManufacturer_Apple, 0, 0};
	OSStatus e = AudioComponentInstanceNew(AudioComponentFindNext(NULL, &is), &call.unit);
	if (e) {
		call.unit = NULL;
		return e;
	}
	enum { says = 0, hears = 1 };
	AudioObjectID out = aPart(call.out);
	fprintf(stderr, "ZZ %.3f in %u out %u part %u\n", CFAbsoluteTimeGetCurrent(), call.in, call.out, out);
	AURenderCallbackStruct ear = {callHears, NULL}, mouth = {callSays, NULL};
	AUVoiceIOOtherAudioDuckingConfiguration least = {.mEnableAdvancedDucking = false, .mDuckingLevel = kAUVoiceIOOtherAudioDuckingLevelMin};
	AudioUnitSetProperty(call.unit, kAUVoiceIOProperty_OtherAudioDuckingConfiguration, kAudioUnitScope_Global, 0, &least, sizeof least);
	if ((ZZ(1, e = AudioUnitSetProperty(call.unit, kAudioOutputUnitProperty_CurrentDevice, kAudioUnitScope_Global, says, &out, sizeof out))) ||
		(ZZ(2, e = AudioUnitSetProperty(call.unit, kAudioOutputUnitProperty_CurrentDevice, kAudioUnitScope_Global, hears, &call.in, sizeof call.in))) ||
		(ZZ(3, e = AudioUnitSetProperty(call.unit, kAudioOutputUnitProperty_SetInputCallback, kAudioUnitScope_Global, hears, &ear, sizeof ear))) ||
		(ZZ(4, e = AudioUnitSetProperty(call.unit, kAudioUnitProperty_SetRenderCallback, kAudioUnitScope_Input, says, &mouth, sizeof mouth))) ||
		(ZZ(5, e = AudioUnitSetProperty(call.unit, kAudioUnitProperty_StreamFormat, kAudioUnitScope_Output, hears, &as, sizeof as))) ||
		(ZZ(6, e = AudioUnitSetProperty(call.unit, kAudioUnitProperty_StreamFormat, kAudioUnitScope_Input, says, &as, sizeof as))) ||
		(ZZ(7, e = AudioUnitAddPropertyListener(call.unit, kAudioOutputUnitProperty_IsRunning, callRuns, NULL))) || (ZZ(8, e = AudioUnitInitialize(call.unit)))) letGo();
	return e;
}

static OSStatus alone(OAMic *m) {
	@synchronized(OAMic.class) {
		OSStatus e = made();
		if (e) return e;
		dispatch_sync(gives, ^{
			call.gave = call.before = atomic_load(&call.heard);
			call.since = CFAbsoluteTimeGetCurrent();
			by = m;
		});
		if ((e = ZZ(100, AudioOutputUnitStart(call.unit)))) {
			dispatch_sync(gives, ^{ by = nil; });
			letGo();
			return e;
		}
		othersAreLoud();
		return 0;
	}
}

int mic_start(uintptr_t h, int byItself, void **out) {
	@autoreleasepool {
		OAMic *m = [OAMic new];
		m->h = h;
		OSStatus e = byItself ? alone(m) : plain(m);
		if (!e) *out = (void *)CFBridgingRetain(m);
		return e;
	}
}

void mic_stop(void *mic) {
	@autoreleasepool {
		OAMic *m = CFBridgingRelease(mic);
		if (m->queue) {
			AudioObjectRemovePropertyListenerBlock(kAudioObjectSystemObject, &input, m->news, m->changed);
			dispatch_sync(m->news, ^{}); // one that was called already is over then
			AudioQueueRemovePropertyListener(m->queue, kAudioQueueProperty_IsRunning, runs, (__bridge void *)m);
			AudioQueueStop(m->queue, true);
			AudioQueueDispose(m->queue, true);
			return;
		}
		@synchronized(OAMic.class) {
			__block BOOL mine = NO, deaf = NO;
			dispatch_sync(gives, ^{
				if ((mine = by == m)) by = nil;
				deaf = call.gave == call.before && CFAbsoluteTimeGetCurrent() - call.since > 1;
			});
			if (!mine) return; // somebody else listens by it since
			AudioOutputUnitStop(call.unit);
			if (deaf || !callFits()) letGo(); // the next one is made anew
		}
	}
}

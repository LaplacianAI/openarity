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

// OAMic is a microphone that is on: by a queue, or, where it leaves out what this Mac plays,
// by an engine.
@interface OAMic : NSObject {
@public
	uintptr_t h;
	AudioQueueRef queue;
	AVAudioEngine *engine;
	AVAudioConverter *by;
	id stopped;
	BOOL over;
	dispatch_queue_t news;
	AudioObjectPropertyListenerBlock chosen;
}
@end
@implementation OAMic
@end

enum { rate = 16000 };

static const AudioObjectPropertyAddress theChosen = {kAudioHardwarePropertyDefaultInputDevice, kAudioObjectPropertyScopeGlobal, kAudioObjectPropertyElementMain};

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
	return 0;
}

// gives hands on what the engine heard, as so many samples a second as is wanted, of the first
// of its tracks: that is the one macOS made.
static void gives(OAMic *m, AVAudioPCMBuffer *b) {
	AVAudioPCMBuffer *out = [[AVAudioPCMBuffer alloc] initWithPCMFormat:m->by.outputFormat frameCapacity:(AVAudioFrameCount)(b.frameLength * rate / b.format.sampleRate) + 64];
	__block BOOL given = NO;
	[m->by convertToBuffer:out error:nil withInputFromBlock:^(AVAudioPacketCount n, AVAudioConverterInputStatus *is) {
		*is = given ? AVAudioConverterInputStatus_NoDataNow : AVAudioConverterInputStatus_HaveData;
		AVAudioBuffer *next = given ? nil : b;
		given = YES;
		return next;
	}];
	@synchronized(m) {
		if (!m->over && out.frameLength) micHeard(m->h, out.int16ChannelData[0], (int)out.frameLength * 2);
	}
}

// alone listens as a call does. What is wrong with a microphone macOS throws, or gives as an
// error.
static OSStatus alone(OAMic *m) {
	enum { cannot = -1 };
	NSError *no = nil;
	@try {
		m->engine = [AVAudioEngine new];
		AVAudioInputNode *in = m->engine.inputNode;
		if (![in setVoiceProcessingEnabled:YES error:&no]) return no.code ? (OSStatus)no.code : cannot;
		const char *zz = getenv("ZZ_DUCK") ?: "";
		AVAudioVoiceProcessingOtherAudioDuckingConfiguration least = {.enableAdvancedDucking = NO, .duckingLevel = AVAudioVoiceProcessingOtherAudioDuckingLevelMin}, more = {.enableAdvancedDucking = YES, .duckingLevel = AVAudioVoiceProcessingOtherAudioDuckingLevelMin};
		if (strstr(zz, "before")) in.voiceProcessingOtherAudioDuckingConfiguration = least;
		if (strstr(zz, "advanced")) in.voiceProcessingOtherAudioDuckingConfiguration = more;
		AVAudioFormat *from = [in outputFormatForBus:0];
		if (from.sampleRate <= 0 || !from.channelCount) return cannot;
		m->by = [[AVAudioConverter alloc] initFromFormat:from toFormat:[[AVAudioFormat alloc] initWithCommonFormat:AVAudioPCMFormatInt16 sampleRate:rate channels:1 interleaved:YES]];
		if (!m->by) return cannot;
		m->by.channelMap = @[ @0 ];
		__weak OAMic *weak = m;
		[in installTapOnBus:0 bufferSize:(AVAudioFrameCount)(from.sampleRate / 50) format:from block:^(AVAudioPCMBuffer *b, AVAudioTime *at) {
			OAMic *mic = weak;
			if (mic) gives(mic, b);
		}];
		m->stopped = [NSNotificationCenter.defaultCenter addObserverForName:AVAudioEngineConfigurationChangeNotification object:m->engine queue:nil usingBlock:^(NSNotification *n) {
			OAMic *mic = weak;
			if (!mic) return;
			@synchronized(mic) {
				if (!mic->over) micChanged(mic->h);
			}
		}];
		if ([m->engine startAndReturnError:&no]) {
			if (strstr(zz, "after")) in.voiceProcessingOtherAudioDuckingConfiguration = least;
			AUVoiceIOOtherAudioDuckingConfiguration is = {0}, want = {.mEnableAdvancedDucking = false, .mDuckingLevel = kAUVoiceIOOtherAudioDuckingLevelMin}; UInt32 size = sizeof is; OSStatus e1 = 0;
			if (strstr(zz, "unit")) e1 = AudioUnitSetProperty(in.audioUnit, kAUVoiceIOProperty_OtherAudioDuckingConfiguration, kAudioUnitScope_Global, 0, &want, sizeof want);
			OSStatus e2 = AudioUnitGetProperty(in.audioUnit, kAUVoiceIOProperty_OtherAudioDuckingConfiguration, kAudioUnitScope_Global, 0, &is, &size);
			fprintf(stderr, "    zz_try_test.go:0: '%s': set %d, get %d: advanced %d level %d\n", zz, (int)e1, (int)e2, is.mEnableAdvancedDucking, (int)is.mDuckingLevel);
			return 0;
		}
	} @catch (NSException *e) {
	}
	if (m->stopped) [NSNotificationCenter.defaultCenter removeObserver:m->stopped];
	m->over = YES;
	return no.code ? (OSStatus)no.code : cannot;
}

int mic_start(uintptr_t h, int byItself, void **out) {
	@autoreleasepool {
		OAMic *m = [OAMic new];
		m->h = h;
		OSStatus e = byItself ? alone(m) : plain(m);
		if (e) return e;
		m->news = dispatch_queue_create("openarity.microphone", DISPATCH_QUEUE_SERIAL);
		m->chosen = ^(UInt32 n, const AudioObjectPropertyAddress *what) { micChanged(h); };
		AudioObjectAddPropertyListenerBlock(kAudioObjectSystemObject, &theChosen, m->news, m->chosen);
		*out = (void *)CFBridgingRetain(m);
		return 0;
	}
}

void mic_stop(void *mic) {
	@autoreleasepool {
		OAMic *m = CFBridgingRelease(mic);
		AudioObjectRemovePropertyListenerBlock(kAudioObjectSystemObject, &theChosen, m->news, m->chosen);
		dispatch_sync(m->news, ^{}); // one that was called already is over then
		if (m->queue) {
			AudioQueueRemovePropertyListener(m->queue, kAudioQueueProperty_IsRunning, runs, (__bridge void *)m);
			AudioQueueStop(m->queue, true);
			AudioQueueDispose(m->queue, true);
			return;
		}
		@synchronized(m) { // so is one that is called just now, and none comes after it
			m->over = YES;
		}
		[NSNotificationCenter.defaultCenter removeObserver:m->stopped];
		[m->engine.inputNode removeTapOnBus:0];
		[m->engine stop];
	}
}

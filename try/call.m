// call: how macOS's echo removal behaves when one engine is kept and also plays.
//   call tone <device|-> <hertz>   plays a tone for ever
//   call meter <device> <channels> how loud 500 Hz (the music) and 1000 Hz (its own) are there, each 50 ms
//   call try                       the trial itself
#import <AVFoundation/AVFoundation.h>
#import <AudioToolbox/AudioToolbox.h>
#import <CoreAudio/CoreAudio.h>

static double now(void) { return [NSDate date].timeIntervalSince1970; }
static CFStringRef uid(const char *name) {
	AudioObjectPropertyAddress all = {kAudioHardwarePropertyDevices, kAudioObjectPropertyScopeGlobal, 0}, n = {kAudioObjectPropertyName, kAudioObjectPropertyScopeGlobal, 0}, u = {kAudioDevicePropertyDeviceUID, kAudioObjectPropertyScopeGlobal, 0};
	UInt32 size = 0; AudioObjectGetPropertyDataSize(kAudioObjectSystemObject, &all, 0, NULL, &size); AudioObjectID ids[64]; AudioObjectGetPropertyData(kAudioObjectSystemObject, &all, 0, NULL, &size, ids);
	for (UInt32 i = 0; i < size / 4; i++) { CFStringRef is = NULL; UInt32 s = sizeof is; if (AudioObjectGetPropertyData(ids[i], &n, 0, NULL, &s, &is) || ![(__bridge NSString *)is isEqual:@(name)]) continue; CFStringRef id = NULL; s = sizeof id; AudioObjectGetPropertyData(ids[i], &u, 0, NULL, &s, &id); return id; }
	return NULL;
}

// the tone
static double hertz, at;
static void more(void *x, AudioQueueRef q, AudioQueueBufferRef b) {
	int16_t *s = b->mAudioData; int n = b->mAudioDataBytesCapacity / 2;
	for (int i = 0; i < n; i++, at++) s[i] = 6553 * sin(2 * M_PI * hertz * at / 48000);
	b->mAudioDataByteSize = n * 2; AudioQueueEnqueueBuffer(q, b, 0, NULL);
}
static void tone(const char *device) {
	AudioStreamBasicDescription as = {48000, kAudioFormatLinearPCM, kAudioFormatFlagIsSignedInteger | kAudioFormatFlagIsPacked, 2, 1, 2, 1, 16, 0}; AudioQueueRef q; AudioQueueNewOutput(&as, more, NULL, NULL, NULL, 0, &q);
	if (strcmp(device, "-")) { CFStringRef id = uid(device); AudioQueueSetProperty(q, kAudioQueueProperty_CurrentDevice, &id, sizeof id); }
	for (int i = 0; i < 4; i++) { AudioQueueBufferRef b; AudioQueueAllocateBuffer(q, 4800, &b); more(NULL, q, b); }
	fprintf(stderr, "tone %s %.0f: %d\n", device, hertz, (int)AudioQueueStart(q, NULL)); while (1) sleep(1000);
}

// the meter
static double part(const int16_t *s, int n, int c, int k, double f) {
	double re = 0, im = 0; for (int i = 0; i < n; i++) { double a = 2 * M_PI * f * i / 48000; re += s[i * c + k] * cos(a); im += s[i * c + k] * sin(a); }
	return 2 * sqrt(re * re + im * im) / n / 32768;
}
static void metered(void *x, AudioQueueRef q, AudioQueueBufferRef b, const AudioTimeStamp *t, UInt32 n, const AudioStreamPacketDescription *d) {
	int c = *(int *)x, m = b->mAudioDataByteSize / 2 / c; double a = 0, o = 0; for (int k = 0; k < c; k++) { a = fmax(a, part(b->mAudioData, m, c, k, 500)); o = fmax(o, part(b->mAudioData, m, c, k, 1000)); }
	if (m) { printf("%.3f %.4f %.4f\n", now(), a, o); fflush(stdout); } AudioQueueEnqueueBuffer(q, b, 0, NULL);
}
static void meter(const char *device, int k) {
	static int channels; channels = k; AudioStreamBasicDescription as = {48000, kAudioFormatLinearPCM, kAudioFormatFlagIsSignedInteger | kAudioFormatFlagIsPacked, 2 * k, 1, 2 * k, k, 16, 0}; AudioQueueRef q; OSStatus e = AudioQueueNewInput(&as, metered, &channels, NULL, NULL, 0, &q); CFStringRef id = uid(device);
	if (!e) e = AudioQueueSetProperty(q, kAudioQueueProperty_CurrentDevice, &id, sizeof id);
	for (int i = 0; i < 4; i++) { AudioQueueBufferRef b; AudioQueueAllocateBuffer(q, 4800 * k, &b); AudioQueueEnqueueBuffer(q, b, 0, NULL); }
	if (!e) e = AudioQueueStart(q, NULL); fprintf(stderr, "meter %s: %d\n", device, (int)e); while (1) sleep(1000);
}

// the plain microphone, which hears a tone all the time: how long it did not
static double last, deaf;
static void heard(void *x, AudioQueueRef q, AudioQueueBufferRef b, const AudioTimeStamp *t, UInt32 n, const AudioStreamPacketDescription *d) {
	int16_t *s = b->mAudioData; int m = b->mAudioDataByteSize / 2; double sum = 0; for (int i = 0; i < m; i++) sum += (double)s[i] * s[i];
	double is = now(); if (last) deaf = fmax(deaf, is - last); if (m && sqrt(sum / m) / 32768 > .02) last = is; AudioQueueEnqueueBuffer(q, b, 0, NULL);
}
static void plain(void) {
	AudioStreamBasicDescription as = {16000, kAudioFormatLinearPCM, kAudioFormatFlagIsSignedInteger | kAudioFormatFlagIsPacked, 2, 1, 2, 1, 16, 0}; AudioQueueRef q; AudioQueueNewInput(&as, heard, NULL, NULL, NULL, 0, &q);
	for (int i = 0; i < 10; i++) { AudioQueueBufferRef b; AudioQueueAllocateBuffer(q, 640, &b); AudioQueueEnqueueBuffer(q, b, 0, NULL); } AudioQueueStart(q, NULL);
}

static void mark(NSString *what) { printf("%.3f | %s\n", now(), what.UTF8String); fflush(stdout); }
static void rests(double s) { [NSThread sleepForTimeInterval:s]; }
static void since(NSString *what) { mark([NSString stringWithFormat:@"    the plain microphone was deaf for %.0f ms at most in: %@", deaf * 1000, what]); deaf = 0; }

@interface Call : NSObject { @public AVAudioEngine *e; AVAudioPlayerNode *p; double first, began; int changes; } @end
@implementation Call
- (instancetype)init {
	self = [super init]; NSError *no = nil; double t = now();
	e = [AVAudioEngine new]; AVAudioInputNode *in = e.inputNode; double t1 = now();
	BOOL ok = [in setVoiceProcessingEnabled:YES error:&no]; double t2 = now();
	if (getenv("LEAST")) if (@available(macOS 14.0, *)) in.voiceProcessingOtherAudioDuckingConfiguration = (AVAudioVoiceProcessingOtherAudioDuckingConfiguration){.enableAdvancedDucking = NO, .duckingLevel = AVAudioVoiceProcessingOtherAudioDuckingLevelMin};
	p = [AVAudioPlayerNode new]; [e attachNode:p]; [e connect:p to:e.mainMixerNode format:[[AVAudioFormat alloc] initStandardFormatWithSampleRate:24000 channels:1]];
	AVAudioFormat *f = [in outputFormatForBus:0], *o = [e.outputNode inputFormatForBus:0];
	__weak Call *weak = self;
	[in installTapOnBus:0 bufferSize:960 format:f block:^(AVAudioPCMBuffer *b, AVAudioTime *at) { Call *c = weak; if (c && !c->first) { c->first = now(); mark([NSString stringWithFormat:@"    it hears %.0f ms after start was asked for", (c->first - c->began) * 1000]); } }];
	[NSNotificationCenter.defaultCenter addObserverForName:AVAudioEngineConfigurationChangeNotification object:e queue:nil usingBlock:^(NSNotification *n) { Call *c = weak; if (c) { c->changes++; mark([NSString stringWithFormat:@"    something changed: it runs %d, hears %@", c->e.isRunning, [c->e.inputNode outputFormatForBus:0]]); } }];
	mark([NSString stringWithFormat:@"    made (%d %@): the engine %.0f ms, voice processing %.0f ms, the rest %.0f ms; in %@ out %@", ok, no.localizedDescription ?: @"", (t1 - t) * 1000, (t2 - t1) * 1000, (now() - t2) * 1000, f, o]);
	return self;
}
- (BOOL)on {
	NSError *no = nil; first = 0; began = now(); BOOL ok = NO; @try { ok = [e startAndReturnError:&no]; } @catch (NSException *x) { mark(x.reason); }
	mark([NSString stringWithFormat:@"    start took %.0f ms: %d %@", (now() - began) * 1000, ok, no.localizedDescription ?: @""]); return ok;
}
- (void)plays:(double)seconds {
	AVAudioPCMBuffer *b = [[AVAudioPCMBuffer alloc] initWithPCMFormat:[p outputFormatForBus:0] frameCapacity:24000 * seconds]; b.frameLength = b.frameCapacity; for (int i = 0; i < (int)b.frameLength; i++) b.floatChannelData[0][i] = .2 * sin(2 * M_PI * 1000 * i / 24000);
	[p scheduleBuffer:b completionCallbackType:AVAudioPlayerNodeCompletionDataPlayedBack completionHandler:^(AVAudioPlayerNodeCompletionCallbackType is) { mark(@"    its own was played"); }]; [p play];
}
@end

static void trial(void) {
	plain(); rests(2); deaf = 0;
	mark(@"nothing but the plain microphone"); rests(2); since(@"that");
	mark(@"a call is made and started, the first time"); Call *c = [Call new]; [c on]; rests(4); since(@"the first start");
	mark(@"it plays"); [c plays:3]; rests(1); mark(@"it is held"); [c->p pause]; rests(1); mark(@"it goes on"); [c->p play]; rests(3); since(@"playing");
	mark(@"it is bypassed"); c->e.inputNode.voiceProcessingBypassed = YES; rests(3); mark(@"it is not any more"); c->e.inputNode.voiceProcessingBypassed = NO; rests(3); since(@"the bypass");
	mark(@"stopped"); [c->p stop]; [c->e stop]; rests(3); since(@"the stop");
	mark(@"started again"); [c on]; rests(3); since(@"the second start"); mark(@"it plays"); [c plays:1]; rests(2);
	mark(@"paused"); [c->e pause]; rests(3); since(@"the pause");
	mark(@"started after a pause"); [c on]; rests(3); since(@"the start after a pause");
	mark(@"stopped"); [c->e stop]; rests(1); for (int i = 0; i < 4; i++) { mark(@"on, for a second"); [c on]; rests(1); mark(@"off, for a second"); [c->e stop]; rests(1); } since(@"four times on and off");
	mark(@"let go"); c = nil; rests(3); since(@"that");
	mark(@"another one is made and started"); c = [Call new]; [c on]; rests(3); since(@"another first start"); [c->e stop]; c = nil; rests(2); mark(@"the end");
}

int main(int c, char **v) { @autoreleasepool {
	if (c > 3 && !strcmp(v[1], "tone")) { hertz = atof(v[3]); tone(v[2]); }
	if (c > 3 && !strcmp(v[1], "meter")) meter(v[2], atoi(v[3]));
	dispatch_async(dispatch_get_global_queue(0, 0), ^{ trial(); exit(0); }); dispatch_main();
}}

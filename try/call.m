// call: how macOS's echo removal behaves when one engine is kept and also plays.
//   call tone <device|-> <hertz>   plays a tone for ever
//   call meter <device> <channels> how loud 500 Hz (the music) and 1000 Hz (its own) are there, each 50 ms
//   call loud                      how loud others are, and it is, with the raw voice unit
//   call echo                      what is left of its own voice, where all of it comes back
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
	int c = *(int *)x, m = b->mAudioDataByteSize / 2 / c; double a = 0, o = 0, q2 = 0; for (int k = 0; k < c; k++) { a = fmax(a, part(b->mAudioData, m, c, k, 500)); o = fmax(o, part(b->mAudioData, m, c, k, 1000)); q2 = fmax(q2, part(b->mAudioData, m, c, k, 1500)); }
	if (m) { printf("%.3f %.4f %.4f %.4f\n", now(), a, o, q2); fflush(stdout); } AudioQueueEnqueueBuffer(q, b, 0, NULL);
}
static void meter(const char *device, int k) {
	static int channels; channels = k; AudioStreamBasicDescription as = {48000, kAudioFormatLinearPCM, kAudioFormatFlagIsSignedInteger | kAudioFormatFlagIsPacked, 2 * k, 1, 2 * k, k, 16, 0}; AudioQueueRef q; OSStatus e = AudioQueueNewInput(&as, metered, &channels, NULL, NULL, 0, &q); CFStringRef id = uid(device);
	if (!e) e = AudioQueueSetProperty(q, kAudioQueueProperty_CurrentDevice, &id, sizeof id);
	for (int i = 0; i < 4; i++) { AudioQueueBufferRef b; AudioQueueAllocateBuffer(q, 4800 * k, &b); AudioQueueEnqueueBuffer(q, b, 0, NULL); }
	if (!e) e = AudioQueueStart(q, NULL); fprintf(stderr, "meter %s: %d\n", device, (int)e); while (1) sleep(1000);
}

// the plain microphone, which hears a tone all the time: how long it did not
static double last, deaf, plainLoud; static int plainN;
static void heard(void *x, AudioQueueRef q, AudioQueueBufferRef b, const AudioTimeStamp *t, UInt32 n, const AudioStreamPacketDescription *d) {
	int16_t *s = b->mAudioData; int m = b->mAudioDataByteSize / 2; double sum = 0; for (int i = 0; i < m; i++) sum += (double)s[i] * s[i];
	plainLoud += sum; plainN += m; double is = now(); if (last) deaf = fmax(deaf, is - last); if (m && sqrt(sum / m) / 32768 > .02) last = is; AudioQueueEnqueueBuffer(q, b, 0, NULL);
}
static void plain(void) {
	AudioStreamBasicDescription as = {16000, kAudioFormatLinearPCM, kAudioFormatFlagIsSignedInteger | kAudioFormatFlagIsPacked, 2, 1, 2, 1, 16, 0}; AudioQueueRef q; AudioQueueNewInput(&as, heard, NULL, NULL, NULL, 0, &q);
	for (int i = 0; i < 10; i++) { AudioQueueBufferRef b; AudioQueueAllocateBuffer(q, 640, &b); AudioQueueEnqueueBuffer(q, b, 0, NULL); } AudioQueueStart(q, NULL);
}

static void mark(NSString *what) { printf("%.3f | %s\n", now(), what.UTF8String); fflush(stdout); }
static void rests(double s) { [NSThread sleepForTimeInterval:s]; }
static void since(NSString *what) { mark([NSString stringWithFormat:@"    the plain microphone was deaf for %.0f ms at most in: %@", deaf * 1000, what]); deaf = 0; }


extern OSStatus AudioDeviceDuck(AudioDeviceID device, Float32 level, const AudioTimeStamp *from, Float32 seconds) __attribute__((weak_import));
static AudioDeviceID chosen(AudioObjectPropertySelector which) { AudioObjectPropertyAddress a = {which, kAudioObjectPropertyScopeGlobal, 0}; AudioDeviceID id = 0; UInt32 s = sizeof id; AudioObjectGetPropertyData(kAudioObjectSystemObject, &a, 0, NULL, &s, &id); return id; }

// the voice unit
static AudioUnit unit; static int inRate = 16000, outRate = 24000; static double asked, first, loudIn; static int loudN; static volatile bool held; static int16_t *own; static volatile int ownN, ownAt, times = 1;
static OSStatus hears(void *x, AudioUnitRenderActionFlags *f, const AudioTimeStamp *t, UInt32 bus, UInt32 n, AudioBufferList *none) {
	static int16_t in[16384]; AudioBufferList b = {1, {{1, sizeof in, in}}}; if (n > 16384) return 0; b.mBuffers[0].mDataByteSize = n * 2;
	OSStatus e = AudioUnitRender(unit, f, t, 1, n, &b); if (e) { static int told; if (told++ < 3) printf("%.3f |     it cannot hear: %d\n", now(), (int)e); return e; }
	double sum = 0; for (UInt32 i = 0; i < n; i++) sum += (double)in[i] * in[i]; loudIn += sum; loudN += n; if (!first) first = now(); return 0;
}
static OSStatus gives(void *x, AudioUnitRenderActionFlags *f, const AudioTimeStamp *t, UInt32 bus, UInt32 n, AudioBufferList *b) {
	int16_t *s = b->mBuffers[0].mData; for (UInt32 i = 0; i < n; i++) { s[i] = !held && ownAt < ownN * times ? own[ownAt / times] : 0; ownAt += !held && ownAt < ownN * times; } return 0;
}
#define TRY(what, x) ({ double t0_ = now(); OSStatus e_ = x; double ms_ = (now() - t0_) * 1000; if (e_ || ms_ > 5) mark([NSString stringWithFormat:@"    %s: %d, %.0f ms", what, (int)e_, ms_]); e_; })
static bool makes(void) {
	AudioComponentDescription d = {kAudioUnitType_Output, kAudioUnitSubType_VoiceProcessingIO, kAudioUnitManufacturer_Apple, 0, 0};
	if (TRY("new", AudioComponentInstanceNew(AudioComponentFindNext(NULL, &d), &unit))) return false;
	AURenderCallbackStruct in = {hears, NULL}, out = {gives, NULL};
	TRY("callback in", AudioUnitSetProperty(unit, kAudioOutputUnitProperty_SetInputCallback, kAudioUnitScope_Global, 1, &in, sizeof in)); TRY("callback out", AudioUnitSetProperty(unit, kAudioUnitProperty_SetRenderCallback, kAudioUnitScope_Input, 0, &out, sizeof out));
	AudioStreamBasicDescription as = {inRate, kAudioFormatLinearPCM, kAudioFormatFlagIsSignedInteger | kAudioFormatFlagIsPacked, 2, 1, 2, 1, 16, 0};
	TRY("format in", AudioUnitSetProperty(unit, kAudioUnitProperty_StreamFormat, kAudioUnitScope_Output, 1, &as, sizeof as)); as.mSampleRate = outRate; TRY("format out", AudioUnitSetProperty(unit, kAudioUnitProperty_StreamFormat, kAudioUnitScope_Input, 0, &as, sizeof as));
	if (getenv("LEAST")) { AUVoiceIOOtherAudioDuckingConfiguration least = {.mEnableAdvancedDucking = false, .mDuckingLevel = kAUVoiceIOOtherAudioDuckingLevelMin}; TRY("least", AudioUnitSetProperty(unit, kAUVoiceIOProperty_OtherAudioDuckingConfiguration, kAudioUnitScope_Global, 0, &least, sizeof least)); }
	return true;
}
static void undo(void) { if (AudioDeviceDuck) TRY("others are loud again", AudioDeviceDuck(chosen(kAudioHardwarePropertyDefaultOutputDevice), 1, NULL, .1)); else mark(@"    there is no way to undo it"); }
static void starts(void) {
	first = 0; asked = now(); TRY("start", AudioOutputUnitStart(unit)); while (!first && now() - asked < 6) rests(.005);
	mark([NSString stringWithFormat:@"    it hears %.0f ms after that", (first - asked) * 1000]);
}
static void says(double hz, double seconds) { int n = outRate * seconds; int16_t *s = malloc(n * 2); for (int i = 0; i < n; i++) s[i] = 6553 * sin(2 * M_PI * hz * i / outRate); ownN = 0; ownAt = 0; own = s; ownN = n; }
// by a queue of the same program, as it is today
static void queued(AudioQueueRef q, AudioQueueBufferRef b) {} static void done(void *x, AudioQueueRef q, AudioQueueBufferRef b) {}
static AudioQueueRef byQueue(const int16_t *s, int n) {
	AudioStreamBasicDescription as = {24000, kAudioFormatLinearPCM, kAudioFormatFlagIsSignedInteger | kAudioFormatFlagIsPacked, 2, 1, 2, 1, 16, 0}; AudioQueueRef q; AudioQueueNewOutput(&as, done, NULL, NULL, NULL, 0, &q); AudioQueueBufferRef b; AudioQueueAllocateBuffer(q, n * 2, &b); memcpy(b->mAudioData, s, n * 2); b->mAudioDataByteSize = n * 2; AudioQueueEnqueueBuffer(q, b, 0, NULL); AudioQueueStart(q, NULL); return q;
}
static FILE *inner;
static void innerHeard(void *x, AudioQueueRef q, AudioQueueBufferRef b, const AudioTimeStamp *t, UInt32 n, const AudioStreamPacketDescription *d) {
	int c = *(int *)x, m = b->mAudioDataByteSize / 2 / c; double a = 0, o = 0, p = 0; for (int k = 0; k < c; k++) { a = fmax(a, part(b->mAudioData, m, c, k, 500)); o = fmax(o, part(b->mAudioData, m, c, k, 1000)); p = fmax(p, part(b->mAudioData, m, c, k, 1500)); }
	if (m) { fprintf(inner, "%.3f %.4f %.4f %.4f\n", now(), a, o, p); fflush(inner); } AudioQueueEnqueueBuffer(q, b, 0, NULL);
}
static void measuresInside(void) {
	if (!getenv("INNER")) return; inner = fopen(getenv("INNER"), "w"); static int k = 16; if (getenv("TRACKS")) k = atoi(getenv("TRACKS"));
	AudioStreamBasicDescription as = {48000, kAudioFormatLinearPCM, kAudioFormatFlagIsSignedInteger | kAudioFormatFlagIsPacked, 2 * k, 1, 2 * k, k, 16, 0}; AudioQueueRef q; OSStatus e = AudioQueueNewInput(&as, innerHeard, &k, NULL, NULL, 0, &q);
	AudioDeviceID d = chosen(kAudioHardwarePropertyDefaultOutputDevice); AudioObjectPropertyAddress u = {kAudioDevicePropertyDeviceUID, kAudioObjectPropertyScopeGlobal, 0}; CFStringRef id = NULL; UInt32 s = sizeof id; AudioObjectGetPropertyData(d, &u, 0, NULL, &s, &id);
	if (!e) e = AudioQueueSetProperty(q, kAudioQueueProperty_CurrentDevice, &id, sizeof id); for (int i = 0; i < 4; i++) { AudioQueueBufferRef b; AudioQueueAllocateBuffer(q, 4800 * k, &b); AudioQueueEnqueueBuffer(q, b, 0, NULL); } if (!e) e = AudioQueueStart(q, NULL); mark([NSString stringWithFormat:@"    measures inside as well: %d", (int)e]);
}
static UInt32 used(AudioObjectPropertySelector which) { AudioObjectPropertyAddress a = {kAudioDevicePropertyDeviceIsRunningSomewhere, kAudioObjectPropertyScopeGlobal, 0}; UInt32 is = 9, s = sizeof is; AudioObjectGetPropertyData(chosen(which), &a, 0, NULL, &s, &is); return is; }
static void kept(void) { // nobody else uses the microphone here
	mark([NSString stringWithFormat:@"the microphone is used: %u", used(kAudioHardwarePropertyDefaultInputDevice)]);
	makes(); mark([NSString stringWithFormat:@"made: %u", used(kAudioHardwarePropertyDefaultInputDevice)]); TRY("initialize", AudioUnitInitialize(unit)); mark([NSString stringWithFormat:@"set up: %u", used(kAudioHardwarePropertyDefaultInputDevice)]);
	starts(); rests(1); mark([NSString stringWithFormat:@"on: %u", used(kAudioHardwarePropertyDefaultInputDevice)]); AudioOutputUnitStop(unit); rests(1); mark([NSString stringWithFormat:@"stopped: %u", used(kAudioHardwarePropertyDefaultInputDevice)]);
	for (int i = 0; i < 3; i++) { starts(); rests(.3); AudioOutputUnitStop(unit); rests(.3); } AudioUnitUninitialize(unit); rests(.5); mark([NSString stringWithFormat:@"taken down: %u", used(kAudioHardwarePropertyDefaultInputDevice)]); AudioComponentInstanceDispose(unit); rests(1); mark([NSString stringWithFormat:@"let go: %u", used(kAudioHardwarePropertyDefaultInputDevice)]);
}
static AudioObjectID firstPart(AudioObjectID device) { AudioObjectPropertyAddress a = {kAudioAggregateDevicePropertyActiveSubDeviceList, kAudioObjectPropertyScopeGlobal, 0}; AudioObjectID all[32]; UInt32 s = sizeof all; OSStatus e = AudioObjectGetPropertyData(device, &a, 0, NULL, &s, all); mark([NSString stringWithFormat:@"    parts of %u: %d, %u, the first is %u", device, (int)e, (unsigned)(s / 4), e || s < 4 ? 0 : all[0]]); return e || s < 4 ? device : all[0]; }
static void parts(void) {
	AudioObjectID in = chosen(kAudioHardwarePropertyDefaultInputDevice), out = chosen(kAudioHardwarePropertyDefaultOutputDevice), part = firstPart(out);
	for (int v = 0; v < 7; v++) {
		mark([NSString stringWithFormat:@"way %d", v]);
		AudioComponentDescription d = {kAudioUnitType_Output, kAudioUnitSubType_VoiceProcessingIO, kAudioUnitManufacturer_Apple, 0, 0};
		if (TRY("new", AudioComponentInstanceNew(AudioComponentFindNext(NULL, &d), &unit))) continue;
		if (v == 1) TRY("uninitialize", AudioUnitUninitialize(unit));
		if (v == 2) rests(1);
		if (v != 6) { TRY("the loudspeaker", AudioUnitSetProperty(unit, kAudioOutputUnitProperty_CurrentDevice, v == 3 ? kAudioUnitScope_Output : kAudioUnitScope_Global, 0, &part, sizeof part)); if (v != 4) TRY("the microphone", AudioUnitSetProperty(unit, kAudioOutputUnitProperty_CurrentDevice, v == 3 ? kAudioUnitScope_Input : kAudioUnitScope_Global, 1, &in, sizeof in)); }
		if (v == 5) { TRY("initialize", AudioUnitInitialize(unit)); TRY("uninitialize", AudioUnitUninitialize(unit)); TRY("the loudspeaker", AudioUnitSetProperty(unit, kAudioOutputUnitProperty_CurrentDevice, kAudioUnitScope_Global, 0, &part, sizeof part)); TRY("the microphone", AudioUnitSetProperty(unit, kAudioOutputUnitProperty_CurrentDevice, kAudioUnitScope_Global, 1, &in, sizeof in)); }
		AURenderCallbackStruct ih = {hears, NULL}, ig = {gives, NULL}; AudioUnitSetProperty(unit, kAudioOutputUnitProperty_SetInputCallback, kAudioUnitScope_Global, 1, &ih, sizeof ih); AudioUnitSetProperty(unit, kAudioUnitProperty_SetRenderCallback, kAudioUnitScope_Input, 0, &ig, sizeof ig);
		AudioStreamBasicDescription as = {16000, kAudioFormatLinearPCM, kAudioFormatFlagIsSignedInteger | kAudioFormatFlagIsPacked, 2, 1, 2, 1, 16, 0}; TRY("format in", AudioUnitSetProperty(unit, kAudioUnitProperty_StreamFormat, kAudioUnitScope_Output, 1, &as, sizeof as)); TRY("format out", AudioUnitSetProperty(unit, kAudioUnitProperty_StreamFormat, kAudioUnitScope_Input, 0, &as, sizeof as));
		if (!TRY("initialize", AudioUnitInitialize(unit))) starts();
		AudioOutputUnitStop(unit); AudioUnitUninitialize(unit); AudioComponentInstanceDispose(unit); rests(.5);
	}
	// macOS is told to use one of them for the time that it takes to make one
	mark(@"way 7: another one is chosen while it is made"); AudioObjectPropertyAddress o = {kAudioHardwarePropertyDefaultOutputDevice, kAudioObjectPropertyScopeGlobal, 0}; (void)o; mark(@"    not tried: it is theirs to choose");
}
static void loud(void) {
	measuresInside(); plain(); rests(2); deaf = 0; mark(@"nothing but the plain microphone"); rests(1.5); since(@"that");
	mark(@"the unit is made and set up"); makes(); TRY("initialize", AudioUnitInitialize(unit)); rests(1.5);
	mark(@"others are given their loudness back"); undo(); rests(1.5); since(@"the first time it is made");
	mark(@"started"); starts(); rests(2); since(@"the first start");
	mark(@"given back again"); undo(); rests(1.5);
	mark(@"it plays by the unit"); says(1000, 3); rests(1); mark(@"it is held"); held = true; rests(1); mark(@"it goes on"); held = false; rests(2.5);
	mark(@"it plays by a queue"); int n = 24000 * 2; int16_t *s = malloc(n * 2); for (int i = 0; i < n; i++) s[i] = 6553 * sin(2 * M_PI * 1500 * i / 24000); AudioQueueRef q = byQueue(s, n); rests(.7); mark(@"the queue is held"); AudioQueuePause(q); rests(.7); mark(@"and goes on"); AudioQueueStart(q, NULL); rests(2);
	mark(@"stopped"); TRY("stop", AudioOutputUnitStop(unit)); rests(2); since(@"the stop");
	mark(@"started again"); starts(); rests(2); since(@"the second start");
	mark(@"stopped and taken down"); TRY("stop", AudioOutputUnitStop(unit)); TRY("uninitialize", AudioUnitUninitialize(unit)); rests(2); since(@"taking it down");
	mark(@"set up and started again"); TRY("initialize", AudioUnitInitialize(unit)); undo(); starts(); rests(2); since(@"setting it up again");
	mark(@"let go"); TRY("stop", AudioOutputUnitStop(unit)); TRY("uninitialize", AudioUnitUninitialize(unit)); TRY("dispose", AudioComponentInstanceDispose(unit)); rests(2.5); since(@"letting go");
	mark(@"another one"); makes(); TRY("initialize", AudioUnitInitialize(unit)); undo(); starts(); rests(2); since(@"another one");
	mark(@"let go"); AudioOutputUnitStop(unit); AudioUnitUninitialize(unit); AudioComponentInstanceDispose(unit); rests(1.5); mark(@"the end");
}
// how loud both hear, each quarter of a second
static void both(NSString *what, double seconds) {
	NSMutableString *a = [NSMutableString new], *b = [NSMutableString new]; loudIn = loudN = plainLoud = plainN = 0;
	for (double from = now(); now() - from < seconds;) { rests(.25); [a appendFormat:@" %4.0f", loudN ? 10000 * sqrt(loudIn / loudN) / 32768 : -1]; [b appendFormat:@" %4.0f", plainN ? 10000 * sqrt(plainLoud / plainN) / 32768 : -1]; loudIn = loudN = plainLoud = plainN = 0; }
	mark([NSString stringWithFormat:@"    %-34s the unit  %@", what.UTF8String, a]); mark([NSString stringWithFormat:@"    %-34s a plain one%@", "", b]);
}
static NSData *file(const char *path) { NSData *d = [NSData dataWithContentsOfFile:@(path)]; const char *b = d.bytes; for (NSUInteger i = 12; i + 8 < d.length;) { uint32_t n = *(uint32_t *)(b + i + 4); if (!memcmp(b + i, "data", 4)) return [d subdataWithRange:NSMakeRange(i + 8, MIN(n, d.length - i - 8))]; i += 8 + n + n % 2; } return nil; }
static void person(void) { NSTask *t = [NSTask new]; t.launchPath = @"/usr/bin/say"; t.arguments = @[ @"-v", @"Daniel", @"-a", @"BlackHole 2ch", @"wait a moment, I meant the other one, stop it please" ]; [t launch]; }
static void echo(void) {
	NSData *d = file("/tmp/own.wav"); mark([NSString stringWithFormat:@"its own voice has %.1f s", d.length / 48000.]); double long_ = d.length / 48000. + .5;
	plain(); makes(); TRY("initialize", AudioUnitInitialize(unit)); if (!getenv("DUCKED")) undo(); starts(); if (!getenv("DUCKED")) undo();
	both(@"nothing", 1);
	for (int i = 0; i < 2; i++) { ownN = 0; ownAt = 0; own = (int16_t *)d.bytes; times = outRate / 24000; ownN = (int)d.length / 2; both(@"its own voice by the unit", long_); }
	byQueue(d.bytes, (int)d.length / 2); both(@"its own voice by a queue", long_); byQueue(d.bytes, (int)d.length / 2); both(@"its own voice by a queue", long_);
	person(); both(@"a person alone", 5);
	for (int i = 0; i < 2; i++) { NSTask *o = [NSTask new]; o.launchPath = @"/usr/bin/say"; o.arguments = @[ @"-v", @"Samantha", @"another program says something for a while" ]; [o launch]; both(@"another program", 4); }
	ownN = 0; ownAt = 0; ownN = (int)d.length / 2; rests(1); person(); both(@"a person over its voice, by the unit", 5);
	byQueue(d.bytes, (int)d.length / 2); rests(1); person(); both(@"a person over its voice, by a queue", 5);
	AudioOutputUnitStop(unit); byQueue(d.bytes, (int)d.length / 2); both(@"by a queue, the unit stopped", long_);
	AudioUnitUninitialize(unit); AudioComponentInstanceDispose(unit); rests(2); byQueue(d.bytes, (int)d.length / 2); both(@"by a queue, with no unit", long_);
	mark(@"the end");
}

// knock <device>: something falls down there
static void knock(const char *device) {
	enum { n = 24000 * 35 / 100 }; static int16_t s[n]; for (int i = 0; i < n; i++) s[i] = (arc4random_uniform(40000) - 20000) * exp(-i / 2400.) ; AudioStreamBasicDescription as = {24000, kAudioFormatLinearPCM, kAudioFormatFlagIsSignedInteger | kAudioFormatFlagIsPacked, 2, 1, 2, 1, 16, 0}; AudioQueueRef q; AudioQueueNewOutput(&as, done, NULL, NULL, NULL, 0, &q);
	CFStringRef id = uid(device); AudioQueueSetProperty(q, kAudioQueueProperty_CurrentDevice, &id, sizeof id); AudioQueueBufferRef b; AudioQueueAllocateBuffer(q, sizeof s, &b); memcpy(b->mAudioData, s, sizeof s); b->mAudioDataByteSize = sizeof s; AudioQueueEnqueueBuffer(q, b, 0, NULL); AudioQueueStart(q, NULL); rests(1);
}
int main(int c, char **v) { @autoreleasepool {
	if (c > 2 && !strcmp(v[1], "knock")) { knock(v[2]); return 0; }
	if (c > 3 && !strcmp(v[1], "tone")) { hertz = atof(v[3]); tone(v[2]); }
	if (c > 3 && !strcmp(v[1], "meter")) meter(v[2], atoi(v[3]));
	bool e = c > 1 && !strcmp(v[1], "echo"), k = c > 1 && !strcmp(v[1], "kept"); if (getenv("RATE")) inRate = outRate = atoi(getenv("RATE"));
	dispatch_async(dispatch_get_global_queue(0, 0), ^{ if (e) echo(); else if (k) kept(); else if (c > 1 && !strcmp(v[1], "parts")) parts(); else loud(); exit(0); }); dispatch_main();
}}

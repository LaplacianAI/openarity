// meter <device>: how loud a device is, each 50 ms: "<time> <loudness>"
#import <AudioToolbox/AudioToolbox.h>
#import <CoreAudio/CoreAudio.h>
#import <Foundation/Foundation.h>
static void heard(void *x, AudioQueueRef q, AudioQueueBufferRef b, const AudioTimeStamp *t, UInt32 n, const AudioStreamPacketDescription *d) {
	int16_t *s = b->mAudioData; int c = *(int *)x, m = b->mAudioDataByteSize / 2 / c; double most = 0; for (int k = 0; k < c; k++) { double sum = 0; for (int i = 0; i < m; i++) sum += (double)s[i * c + k] * s[i * c + k]; if (sum > most) most = sum; }
	if (m) { printf("%.3f %.5f\n", [NSDate date].timeIntervalSince1970, sqrt(most / m) / 32768); fflush(stdout); }
	AudioQueueEnqueueBuffer(q, b, 0, NULL);
}
int main(int c, char **v) { @autoreleasepool {
	AudioObjectPropertyAddress all = {kAudioHardwarePropertyDevices, kAudioObjectPropertyScopeGlobal, 0}, n = {kAudioObjectPropertyName, kAudioObjectPropertyScopeGlobal, 0}, u = {kAudioDevicePropertyDeviceUID, kAudioObjectPropertyScopeGlobal, 0};
	UInt32 size = 0; AudioObjectGetPropertyDataSize(kAudioObjectSystemObject, &all, 0, NULL, &size); AudioObjectID ids[64]; AudioObjectGetPropertyData(kAudioObjectSystemObject, &all, 0, NULL, &size, ids); CFStringRef uid = NULL;
	for (UInt32 i = 0; i < size / 4; i++) { CFStringRef is = NULL; UInt32 s = sizeof is; if (AudioObjectGetPropertyData(ids[i], &n, 0, NULL, &s, &is) || ![(__bridge NSString *)is isEqual:@(v[1])]) continue; s = sizeof uid; AudioObjectGetPropertyData(ids[i], &u, 0, NULL, &s, &uid); }
	static int k; k = c > 2 ? atoi(v[2]) : 1; AudioStreamBasicDescription as = {48000, kAudioFormatLinearPCM, kAudioFormatFlagIsSignedInteger | kAudioFormatFlagIsPacked, 2 * k, 1, 2 * k, k, 16, 0}; AudioQueueRef q; OSStatus e = AudioQueueNewInput(&as, heard, &k, NULL, NULL, 0, &q); if (!e) e = AudioQueueSetProperty(q, kAudioQueueProperty_CurrentDevice, &uid, sizeof uid);
	for (int i = 0; i < 4; i++) { AudioQueueBufferRef b; AudioQueueAllocateBuffer(q, 4800 * k, &b); AudioQueueEnqueueBuffer(q, b, 0, NULL); }
	if (!e) e = AudioQueueStart(q, NULL); fprintf(stderr, "meter %s: %d\n", v[1], (int)e); while (1) sleep(1000);
}}

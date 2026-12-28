// both: one loudspeaker that is two, as the default one: what is played goes to "BlackHole 16ch", and into the microphone "BlackHole 2ch" as an echo. It lives as long as this.
#import <CoreAudio/CoreAudio.h>
#import <Foundation/Foundation.h>
static NSString *uid(NSString *name) {
	AudioObjectPropertyAddress all = {kAudioHardwarePropertyDevices, kAudioObjectPropertyScopeGlobal, 0}, n = {kAudioObjectPropertyName, kAudioObjectPropertyScopeGlobal, 0}, u = {kAudioDevicePropertyDeviceUID, kAudioObjectPropertyScopeGlobal, 0};
	UInt32 size = 0; AudioObjectGetPropertyDataSize(kAudioObjectSystemObject, &all, 0, NULL, &size); AudioObjectID ids[64]; AudioObjectGetPropertyData(kAudioObjectSystemObject, &all, 0, NULL, &size, ids);
	for (UInt32 i = 0; i < size / 4; i++) { CFStringRef is = NULL; UInt32 s = sizeof is; if (AudioObjectGetPropertyData(ids[i], &n, 0, NULL, &s, &is) || ![(__bridge NSString *)is isEqual:name]) continue; s = sizeof is; AudioObjectGetPropertyData(ids[i], &u, 0, NULL, &s, &is); return (__bridge NSString *)is; }
	return nil;
}
int main(void) { @autoreleasepool {
	NSString *a = uid(@"BlackHole 16ch"), *b = uid(@"BlackHole 2ch"); NSLog(@"%@ %@", a, b); if (!a || !b) return 1;
	NSDictionary *d = @{@kAudioAggregateDeviceNameKey: @"Both", @kAudioAggregateDeviceUIDKey: @"both-of-them", @kAudioAggregateDeviceIsStackedKey: @1, @kAudioAggregateDeviceMainSubDeviceKey: a, @kAudioAggregateDeviceSubDeviceListKey: @[@{@kAudioSubDeviceUIDKey: a}, @{@kAudioSubDeviceUIDKey: b, @kAudioSubDeviceDriftCompensationKey: @1}]};
	AudioObjectID id = 0; OSStatus e = AudioHardwareCreateAggregateDevice((__bridge CFDictionaryRef)d, &id); NSLog(@"made %d: %u", (int)e, id); if (e) return 1;
	sleep(1); AudioObjectPropertyAddress out = {kAudioHardwarePropertyDefaultOutputDevice, kAudioObjectPropertyScopeGlobal, 0}; e = AudioObjectSetPropertyData(kAudioObjectSystemObject, &out, 0, NULL, sizeof id, &id); NSLog(@"it is the default one: %d", (int)e);
	printf("ready\n"); fflush(stdout); while (1) sleep(1000);
}}

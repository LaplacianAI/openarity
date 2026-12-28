//go:build darwin

#import <AVFoundation/AVFoundation.h>
#include "_cgo_export.h"

// OASay is a sentence that one of macOS's voices says into memory.
@interface OASay : NSObject {
@public
	uintptr_t h;
	AVSpeechSynthesizer *by;
	AVAudioConverter *to;
	BOOL over;
}
@end
@implementation OASay
@end

// voiceFor is the voice that macOS has for a language, or none. Asked twice at once it says at
// times that there is none.
static AVSpeechSynthesisVoice *voiceFor(NSString *language) {
	@synchronized(AVSpeechSynthesisVoice.class) {
		return [AVSpeechSynthesisVoice voiceWithLanguage:language];
	}
}

// voice_of is that voice, by the name that people know. The caller frees it.
char *voice_of(const char *language) {
	@autoreleasepool {
		AVSpeechSynthesisVoice *v = voiceFor(@(language));
		return v ? strdup(v.name.UTF8String) : NULL;
	}
}

static void ends(OASay *s) {
	@synchronized(s) { // it may be stopped on another thread: then its handle is gone
		if (s->over) return;
		s->over = YES;
		sayOver(s->h);
	}
}

// says hands on what was made, as so many samples a second as is wanted.
static void says(OASay *s, AVAudioPCMBuffer *b, double rate) {
	if (!s->to) {
		AVAudioFormat *as = [[AVAudioFormat alloc] initWithCommonFormat:AVAudioPCMFormatInt16 sampleRate:rate channels:1 interleaved:YES];
		s->to = [[AVAudioConverter alloc] initFromFormat:b.format toFormat:as];
	}
	AVAudioPCMBuffer *out = [[AVAudioPCMBuffer alloc] initWithPCMFormat:s->to.outputFormat frameCapacity:(AVAudioFrameCount)(b.frameLength * rate / b.format.sampleRate) + 64];
	__block BOOL given = NO;
	[s->to convertToBuffer:out error:nil withInputFromBlock:^(AVAudioPacketCount n, AVAudioConverterInputStatus *is) {
		*is = given ? AVAudioConverterInputStatus_NoDataNow : AVAudioConverterInputStatus_HaveData;
		AVAudioBuffer *gives = given ? nil : b;
		given = YES;
		return gives;
	}];
	@synchronized(s) {
		if (!s->over && out.frameLength) sayMade(s->h, out.int16ChannelData[0], (int)out.frameLength * 2);
	}
}

// say_start has some words said, by the voice of a language. macOS does it in its main loop.
void *say_start(uintptr_t h, const char *words, const char *language, double rate) {
	OASay *s = [OASay new];
	s->h = h;
	NSString *text = @(words), *in = @(language);
	void *out = (void *)CFBridgingRetain(s);
	dispatch_async(dispatch_get_main_queue(), ^{
		if (s->over) return;
		AVSpeechUtterance *u = [AVSpeechUtterance speechUtteranceWithString:text];
		u.voice = voiceFor(in);
		s->by = [AVSpeechSynthesizer new];
		[s->by writeUtterance:u toBufferCallback:^(AVAudioBuffer *b) {
			AVAudioPCMBuffer *p = (AVAudioPCMBuffer *)b;
			if (s->over) return;
			if (p.frameLength) says(s, p, rate); else ends(s);
		}];
	});
	return out;
}

// say_stop is that nobody wants the rest of it. Nothing of it comes after this.
void say_stop(void *say) {
	OASay *s = CFBridgingRelease(say);
	dispatch_block_t stops = ^{
		@synchronized(s) {
			s->over = YES;
		}
		[s->by stopSpeakingAtBoundary:AVSpeechBoundaryImmediate];
		s->by = nil;
	};
	if (NSThread.isMainThread) stops(); else dispatch_sync(dispatch_get_main_queue(), stops);
}

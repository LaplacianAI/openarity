#include <stdint.h>

// mic_may is whether this app may hear them: 1, 0 where they were not asked yet, 2 where not.
int mic_may(void);

// mic_ask has macOS ask them. micAsked is told what they said, on some thread.
void mic_ask(uintptr_t h);

// mic_start begins to listen at the microphone that is chosen in macOS. micHeard gets the
// sound, 20 ms at a time or a little more, and micChanged that another one was chosen, or that
// this one is gone, each on some thread. With alone macOS takes out of it what this Mac plays,
// as in a call: that takes a second to begin the first time, and not every microphone can. out
// is what mic_stop ends, after which neither is called. It gives macOS's error, or 0.
int mic_start(uintptr_t h, int alone, void **out);
void mic_stop(void *mic);

// voice_of is the name of macOS's voice for a language, or none. The caller frees it.
char *voice_of(const char *language);

// say_start has that voice say some words into memory, in macOS's main loop. sayMade gets the
// sound, as so many samples a second as rate says, a piece at a time, and sayOver that this
// was all of it. say_stop has it say no more: after that neither is called. It is called
// once in any case.
void *say_start(uintptr_t h, const char *words, const char *language, double rate);
void say_stop(void *say);

// loud_start is something to be played, of so many samples a second, loud_put more of it, and
// loud_end that this was all: loudOver is told, on some thread, once it was heard to its end.
// loud_stop is silent at once, and is called once in any case. After it loudOver is not
// called. The first two give macOS's error, or 0.
int loud_start(uintptr_t h, double rate, void **out);
int loud_put(void *loud, const void *sound, int n);
void loud_end(void *loud);

// loud_holds has it be silent at once, or else go on where it was.
void loud_holds(void *loud, int yes);
void loud_stop(void *loud);

#include <stdint.h>

// mic_may is whether this app may hear them: 1, 0 where they were not asked yet, 2 where not.
int mic_may(void);

// mic_ask has macOS ask them. micAsked is told what they said, on some thread.
void mic_ask(uintptr_t h);

// mic_start begins to listen at the microphone that is chosen in macOS. micHeard gets the
// sound, 20 ms at a time, and micChanged that another one was chosen, or that this one is
// gone, each on some thread. out is what mic_stop ends, after which neither is called. It
// gives macOS's error, or 0.
int mic_start(uintptr_t h, void **out);
void mic_stop(void *mic);

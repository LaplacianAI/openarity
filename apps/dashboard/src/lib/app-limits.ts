/**
 * Every limit on a tool's own screen (an MCP App), in one place: what the
 * brain's proxy keeps, how it is drawn, how long it is waited for, and how
 * much of what it asks is shown to the person.
 */

/**
 * The most domains of each kind the brain's proxy keeps, and the longest
 * (internal/api/appsproxy/csp.go): past them its address could be refused.
 */
export const MAX_DOMAINS = 32;
export const MAX_DOMAIN_LENGTH = 260;

/** The most of a `ui/message` the dashboard sends as the person's words. */
export const MAX_MESSAGE = 8000;

/** The tallest an app is drawn in the conversation; past it, it scrolls inside. */
export const MAX_HEIGHT = 720;
/** The shortest: room for a line and its frame, whatever the app says. */
export const MIN_HEIGHT = 48;
/** The height an app is given before it says what it wants. */
export const FIRST_HEIGHT = 180;
/** How many pages' heights are remembered, so a page drawn again does not jump. */
export const HEIGHTS_KEPT = 200;

/** How long the proxy has to say it is ready before the app is said not to have opened, in milliseconds. */
export const OPEN_WITHIN_MS = 10_000;

/** How many times a call the brain is pacing is tried again, and the longest wait between, in seconds. */
export const PACED_TRIES = 8;
export const LONGEST_WAIT_S = 30;

/**
 * The most of a call, as JSON, the person is asked about. A call bigger than
 * this cannot be read in a question, so it is not made: a yes to what was
 * not seen is no yes.
 */
export const MOST_ASKED = 100_000;

/** The most questions one app may have waiting; past it, what it asks is refused unasked. */
export const MOST_WAITING = 3;

/**
 * How long a question is shown before an answer counts, in milliseconds: a
 * click meant for the question before, or a double click, does not answer one
 * the person has not read.
 */
export const READ_FIRST_MS = 300;

/** The most characters of one argument shown at first; the rest is counted, and shown on asking. */
export const SHOWN_CHARS = 10_000;

/** The most characters of a tool's name shown in a line about it; past them it is cut, with an ellipsis. */
export const SHOWN_NAME = 128;

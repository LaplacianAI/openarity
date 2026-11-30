//go:build linux && race

package codebox

// raceBuild is a binary built with -race, whose ThreadSanitizer maps its
// shadow memory as data: RLIMIT_DATA would kill it at start. No release
// build has it.
const raceBuild = true

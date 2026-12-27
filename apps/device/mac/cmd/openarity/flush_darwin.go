package main

import (
	"os"

	"golang.org/x/sys/unix"
)

// flush forgets what was typed at a terminal and not read yet: whole lines, and
// one that was not ended.
func flush(terminal *os.File) {
	const read = 1 // FREAD: what is on its way in, and not out
	_ = unix.IoctlSetPointerInt(int(terminal.Fd()), unix.TIOCFLUSH, read)
}

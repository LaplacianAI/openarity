package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"strings"
	"sync"
)

// exitOutputBytes bounds the output kept for the exit file: the end of what
// the server and the shim printed, which says why. The brain reads it with the
// same bound (sandbox.ExitOutputBytes in apps/brain), and keeps less.
const exitOutputBytes = 16 << 10

// exitCode is what the shim exits with when it fails; main exits so.
const exitCode = 1

// tail keeps about the last limit bytes written to it. The server's stderr
// copier writes to it as the shim's logger does; writeExit reads it after.
type tail struct {
	mu    sync.Mutex
	limit int
	b     []byte
	cut   bool
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > t.limit {
		t.cut = true
		if len(t.b) > 2*t.limit {
			t.b = append(t.b[:0], t.b[len(t.b)-t.limit:]...)
		}
	}
	return len(p), nil
}

// String is the last limit bytes, without the line a cut landed in unless it
// is the only one: the brain blanks secrets only where they are whole.
func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := string(t.b[max(0, len(t.b)-t.limit):])
	if t.cut {
		if i := strings.IndexByte(strings.TrimRight(s, "\n"), '\n'); i >= 0 {
			s = s[i+1:]
		}
	}
	return s
}

// exitRecord is the exit file: what a provider that keeps nothing of an
// ended command reads in its place. The brain reads it as e2b.shimExit; a
// test on each side reads the same example.
type exitRecord struct {
	ExitCode int    `json:"exit_code"`
	Output   string `json:"output"`
}

// writeExit leaves how the shim ended at path: its exit code, and the end of
// its output with the line main prints last. A failure is only logged: the
// shim is failing anyway.
func writeExit(path string, last *tail, end error, logger *slog.Logger) {
	_, _ = fmt.Fprintln(last, "sandbox:", end)
	b, err := json.Marshal(exitRecord{ExitCode: exitCode, Output: last.String()})
	if err == nil {
		err = writeFileAtomic(path, b)
	}
	if err != nil {
		logger.Warn("writing the exit file", "path", path, "err", err.Error())
	}
}

// clearExitFile removes an exit file an earlier start left, which is not this
// one's. One that cannot be removed is emptied, which the brain reads as no
// file. One that can be neither fails the start, so that it is not missed:
// the brain still reads that file then, an earlier run's output as this
// one's, which takes a file in the room's own /tmp its user cannot write.
func clearExitFile(path string) error {
	return clearWith(path, os.Remove, os.Truncate)
}

// clearWith is clearExitFile with the calls it makes, for its test. A file
// gone by the time it is emptied, as a read-only filesystem may answer, is
// as good as removed.
func clearWith(path string, remove func(string) error, truncate func(string, int64) error) error {
	err := remove(path)
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	terr := truncate(path, 0)
	if terr == nil || errors.Is(terr, fs.ErrNotExist) {
		return nil
	}
	return fmt.Errorf("an old exit file at %s can be neither removed (%w) nor emptied (%w)", path, err, terr)
}

// writeFileAtomic writes b to path whole or not at all, so a reader never
// sees half of it.
func writeFileAtomic(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

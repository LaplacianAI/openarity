package main

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
)

// exitOutputBytes bounds the output kept for the exit file: the end of what
// the server and the shim printed, which says why.
const exitOutputBytes = 16 << 10

// exitCode is what the shim exits with when it fails; main exits so.
const exitCode = 1

// tail keeps the last max bytes written to it.
type tail struct {
	max int
	b   []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 2*t.max {
		t.b = append(t.b[:0], t.b[len(t.b)-t.max:]...)
	}
	return len(p), nil
}

func (t *tail) String() string {
	return string(t.b[max(0, len(t.b)-t.max):])
}

// exitRecord is the exit file: what a provider that keeps nothing of an
// ended command reads in its place.
type exitRecord struct {
	ExitCode int    `json:"exit_code"`
	Output   string `json:"output"`
}

// writeExit leaves how the shim ended at path: its exit code, and the end of
// its output with the line main prints last. It is written whole or not at
// all, so a reader never sees half of it. A failure is only logged: the
// shim is failing anyway.
func writeExit(path string, last *tail, end error, logger *slog.Logger) {
	fmt.Fprintln(last, "sandbox:", end)
	b, err := json.Marshal(exitRecord{ExitCode: exitCode, Output: last.String()})
	if err == nil {
		tmp := path + ".tmp"
		if err = os.WriteFile(tmp, b, 0o600); err == nil {
			err = os.Rename(tmp, path)
		}
	}
	if err != nil {
		logger.Warn("writing the exit file", "path", path, "err", err.Error())
	}
}

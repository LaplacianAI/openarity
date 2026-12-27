package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/LaplacianAI/openarity/apps/device/internal/local"
	"github.com/LaplacianAI/openarity/apps/device/internal/shell"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// guards is the command by which this program is the guard of an engine.
const guards = "guard"

// helped is an app with the small model, where the engine for that lies beside this
// program, as it does in the app. The model itself comes once this Mac is linked.
func helped(o shell.Options, self string) shell.Options {
	engine := filepath.Join(filepath.Dir(self), "engine", "llama-server")
	if _, err := os.Stat(engine); err != nil || o.Folder == "" {
		o.Mind = understand.Window{}
		return o
	}
	m := &local.Small{Of: local.Qev, Folder: filepath.Join(o.Folder, "models"), Engine: engine, Guard: []string{self, guards}}
	o.Judge, o.Mind = &understand.Judge{Model: m}, understand.Window{Model: m}
	o.Small = func(ctx context.Context, told func(at, of int64, waits error)) error {
		waited := false
		err := m.Run(ctx, func(at int64, waits error) {
			if waits != nil && !waited {
				fmt.Fprintln(os.Stderr, "the small model waits:", waits)
			}
			waited = waits != nil
			told(at, m.Of.Size, waits)
		})
		if err != nil && ctx.Err() == nil {
			fmt.Fprintln(os.Stderr, "the small model does not come:", err)
		}
		return err
	}
	return o
}

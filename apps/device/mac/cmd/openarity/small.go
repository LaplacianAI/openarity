package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
	"github.com/LaplacianAI/openarity/apps/device/internal/local"
	"github.com/LaplacianAI/openarity/apps/device/internal/shell"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// guards is the command by which this program is the guard of an engine.
const guards = "guard"

// helped is an app with small models: one that decides, and an ear. Each is there where the
// engine for it lies beside this program, as it does in the app. The models themselves come
// once this Mac is linked.
func helped(o shell.Options, self string) shell.Options {
	o.Mind = understand.Window{}
	if m, is := kept(local.Qev, "llama-server", o.Folder, self); is {
		small := &local.Small{Kept: m}
		o.Judge, o.Mind = &understand.Judge{Model: small}, understand.Window{Model: small}
		o.Models = append(o.Models, comes(m.Of, "Everything works without it, but you are asked a little more often.", small.Run))
	}
	if m, is := kept(local.WhisperSmall, "whisper-server", o.Folder, self); is && o.Microphone != nil {
		ear := &local.Whisper{Kept: m}
		o.Ear = ear
		o.Models = append(o.Models, comes(m.Of, "It can’t hear you without it, but you can type.", ear.Run))
	}
	return o
}

// kept is a model of this app, and whether its engine is there to run it.
func kept(of hub.File, engine, folder, self string) (*local.Kept, bool) {
	engine = filepath.Join(filepath.Dir(self), "engine", engine)
	_, err := os.Stat(engine)
	return &local.Kept{Of: of, Folder: filepath.Join(folder, "models"), Engine: engine, Guard: []string{self, guards}}, err == nil && folder != ""
}

// comes is one that is told of on show, and what goes wrong with it in the log too.
func comes(of hub.File, without string, run func(context.Context, func(at int64, waits error)) error) shell.Model {
	return shell.Model{Without: without, Run: func(ctx context.Context, told func(at, of int64, waits error)) error {
		waited := false
		err := run(ctx, func(at int64, waits error) {
			if waits != nil && !waited {
				fmt.Fprintln(os.Stderr, of.Name, "waits:", waits)
			}
			waited = waits != nil
			told(at, of.Size, waits)
		})
		if err != nil && ctx.Err() == nil {
			fmt.Fprintln(os.Stderr, of.Name, "does not come:", err)
		}
		return err
	}}
}

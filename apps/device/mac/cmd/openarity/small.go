package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/apps/device/internal/local"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
	"github.com/LaplacianAI/openarity/apps/device/internal/shell"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// guards is the command by which this program is the guard of an engine.
const guards = "guard"

// helped is an app with who does the smaller jobs: those that they choose, and the small
// models of this Mac. Each of these is there where the engine for it lies beside this
// program, as it does in the app. The models themselves come once this Mac is linked.
func helped(o shell.Options, voices providers.Voices, self string) shell.Options {
	var ear speech.Ear
	var model understand.Model
	whisper, hears := kept(local.WhisperSmall, "whisper-server", o.Folder, self)
	qev, decides := kept(local.Qev, "llama-server", o.Folder, self)
	hearing, deciding := &local.Whisper{Kept: whisper}, &local.Small{Kept: qev}
	if decides {
		model = deciding
	}
	if hears {
		ear = hearing
	}
	who := providers.New(providers.Own{Ear: ear, Model: model, Voice: voices}, keys.Of)
	o.Who, o.Judge, o.Mind = who, &understand.Judge{Model: who.Model()}, understand.Window{Model: who.Model()}
	if decides {
		o.Models = append(o.Models, comes(providers.Decides, "qev 0.8B", qev.Of, "Everything works without it, but you are asked a little more often.",
			func(ctx context.Context, told func(int64, error)) error {
				return who.While(ctx, func(ctx context.Context) error {
					defer told(qev.Of.Size, nil) // nobody waits for the rest of it while it is not wanted
					return deciding.Run(ctx, told)
				})
			}))
	}
	if o.Speaker != nil {
		o.Voice, o.Voices = who.Voice(), "Voices of macOS"
	}
	if o.Microphone != nil {
		o.Ear = who.Ear()
		if hears {
			o.Models = append(o.Models, comes(providers.Hears, "Whisper small", whisper.Of, "It can’t hear you without it, but you can type.", hearing.Run))
		}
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
func comes(job providers.Job, name string, of hub.File, without string, run func(context.Context, func(at int64, waits error)) error) shell.Model {
	return shell.Model{Job: job, Name: name, Size: of.Size, Without: without, Run: func(ctx context.Context, told func(at, of int64, waits error)) error {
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

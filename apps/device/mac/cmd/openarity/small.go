package main

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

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

// ours are the models that come with this app, by what they do.
var ours = map[providers.Job]hub.File{providers.Hears: local.WhisperSmall, providers.Decides: local.Qev}

// helped is an app with who does the smaller jobs: those that they choose, and the small
// models of this Mac. Each of these is there where the engine for it lies beside this
// program, as it does in the app. The models themselves come once this Mac is linked.
func helped(o shell.Options, voices providers.Voices, self string) shell.Options {
	var ear speech.Ear
	var model understand.Model
	whisper, hears := kept("whisper-server", o.Folder, self)
	llama, decides := kept("llama-server", o.Folder, self)
	hearing, deciding := &local.Whisper{Kept: whisper}, &local.Small{Kept: llama, Blind: o.Hands != nil && !o.Hands.Pictures()}
	if decides {
		model = deciding
	}
	if hears {
		ear = hearing
	}
	who := providers.New(providers.Own{Ear: ear, Model: model, Voice: voices}, keys.Of)
	o.Who, o.Judge, o.Mind = who, &understand.Judge{Model: who.Model(), Changed: who.Changed}, understand.Window{Model: who.Model()}
	if decides {
		o.Models = append(o.Models, comes(who, providers.Decides, "qev 0.8B", "Everything works without it, but you are asked a little more often.", deciding.Run))
		o.Others = append(o.Others, shell.Other{Job: providers.Decides, Name: "Kev 4B", File: local.Kev, Licence: "apache-2.0"})
	}
	if o.Speaker != nil {
		o.Voice, o.Voices = who.Voice(), "Voices of macOS"
	}
	if o.Microphone != nil {
		o.Ear = who.Ear()
		if hears {
			o.Models = append(o.Models, comes(who, providers.Hears, "Whisper small", "It can’t hear you without it, but you can type.", hearing.Run))
			o.Others = append(o.Others, shell.Other{Job: providers.Hears, Name: "Whisper large v3 turbo", File: local.WhisperTurbo, Licence: "mit"})
		}
	}
	if len(o.Others) > 0 {
		by := map[providers.Job]string{providers.Hears: "whisper-server", providers.Decides: "llama-server"}
		o.Shelf = &local.Shelf{
			Folder: whisper.Folder, Memory: memory(), Own: append(slices.Collect(maps.Values(ours)), local.QevEyes),
			By: func(job providers.Job) *local.Kept {
				if by[job] == "" {
					return nil
				}
				if k, is := kept(by[job], o.Folder, self); is {
					return k
				}
				return nil
			},
		}
	}
	return o
}

// kept is what runs a model by an engine of this app, and whether that is there.
func kept(engine, folder, self string) (*local.Kept, bool) {
	engine = filepath.Join(filepath.Dir(self), "engine", engine)
	_, err := os.Stat(engine)
	return &local.Kept{Folder: filepath.Join(folder, "models"), Engine: engine, Guard: []string{self, guards}}, err == nil && folder != ""
}

// comes is the model of this Mac that does a job: this one, or another that they got and chose.
// How it comes is told on show, and what goes wrong with it in the log too.
func comes(who *providers.Set, job providers.Job, name, without string, run func(context.Context, hub.File, func(at int64, waits error)) error) shell.Model {
	usual := ours[job]
	return shell.Model{Job: job, Name: name, Size: usual.Size, Without: without, Run: func(ctx context.Context, told func(at, of int64, waits error)) error {
		return who.While(ctx, job, func(ctx context.Context, model string) error {
			of := usual
			if theirs, is := who.Chosen().File(job, model); is {
				of = theirs
			}
			defer told(of.Size, of.Size, nil) // nobody waits for the rest of it while it is not wanted
			waited := false
			err := run(ctx, of, func(at int64, waits error) {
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
		})
	}}
}

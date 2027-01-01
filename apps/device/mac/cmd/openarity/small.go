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

// ear is a model of this Mac that hears.
type ear struct {
	name, licence string
	file          hub.File
}

var (
	qwen    = ear{"Qwen3-ASR 0.6B", "apache-2.0", local.Qwen}
	whisper = ear{"Whisper small", "mit", local.WhisperSmall}
)

// roomy is from how much memory on the bigger one hears them: it takes 1.6 GB of it.
const roomy = 12 << 30

// hears are the one that hears them on a Mac with so much memory, and others that they may get.
// Without an engine for the one it is the other.
func hears(memory int64, byLlama, byWhisper bool) (usual ear, others []ear) {
	switch {
	case !byLlama:
		return whisper, nil
	case !byWhisper:
		return qwen, nil
	case memory < roomy:
		return whisper, []ear{qwen}
	default:
		return qwen, []ear{whisper}
	}
}

// helped is an app with who does the smaller jobs: those that they choose, and the small
// models of this Mac. Each of these is there where the engine for it lies beside this
// program, as it does in the app. The models themselves come once this Mac is linked.
func helped(o shell.Options, voices providers.Voices, self string) shell.Options {
	var own speech.Ear
	var model understand.Model
	byWhisper, whispers := kept("whisper-server", o.Folder, self)
	llama, decides := kept("llama-server", o.Folder, self)
	hearing, deciding := &local.Ears{}, &local.Small{Kept: llama, Blind: o.Hands != nil && !o.Hands.Pictures()}
	if decides {
		model = deciding
	}
	if whispers {
		hearing.Whisper = &local.Whisper{Kept: byWhisper}
	}
	if decides {
		by, _ := kept("llama-server", o.Folder, self)
		hearing.Listener = &local.Listener{Kept: by}
	}
	if whispers || decides {
		own = hearing
	}
	mouth, reads := kept("audiocpp-server", o.Folder, self)
	if reads = reads && voices != nil; reads {
		voices = &local.Mouth{Kept: mouth, System: voices}
	}
	who := providers.New(providers.Own{Ear: own, Model: model, Voice: voices}, keys.Of)
	o.Who, o.Judge, o.Mind = who, &understand.Judge{Model: who.Model(), Changed: who.Changed}, understand.Window{Model: who.Model()}
	o.Meant = understand.Meant{Model: who.Model()}.Is
	o.Told = understand.Told{Model: who.Model()}.Is
	o.Matters, o.Wanted = understand.Matters{Model: who.Here()}.Is, understand.Wanted{Model: who.Here()}.Is
	o.Begins, o.Which = understand.Places{Model: who.Model()}.Of, understand.Which{Model: who.Here()}.Of
	if decides {
		o.Models = append(o.Models, comes(who, providers.Decides, "qev 0.8B", local.Qev, "Everything works without it, but you are asked a little more often.", hub.File.Whole, deciding.Run))
		o.Others = append(o.Others, shell.Other{Job: providers.Decides, Name: "Kev 4B", File: local.Kev, Licence: "apache-2.0"})
	}
	if o.Speaker != nil {
		o.Voice, o.Voices = who.Voice(), "Voices of macOS"
		if m, is := voices.(*local.Mouth); is {
			o.Models = append(o.Models, comes(who, providers.Says, "", hub.File{}, "", hub.File.Whole, m.Run))
			o.Others = append(o.Others, shell.Other{Job: providers.Says, Name: "Pocket TTS, Indian English", File: local.Pocket, Licence: "cc-by-4.0"})
		}
	}
	come := []hub.File{local.WhisperSmall, local.Qev, local.QevEyes} // with this app, and stay
	if o.Microphone != nil {
		o.Ear, o.Tells = who.Ear(), speech.Voices
		if whispers || decides {
			usual, others := hears(memory(), decides, whispers)
			come = append(come, usual.file)
			o.Models = append(o.Models, comes(who, providers.Hears, usual.name, usual.file, "It can’t hear you without it, but you can type.", hearing.Takes, hearing.Run))
			for _, e := range others {
				o.Others = append(o.Others, shell.Other{Job: providers.Hears, Name: e.name, File: e.file, Licence: e.licence})
			}
		}
	}
	if len(o.Others) > 0 {
		o.Shelf = &local.Shelf{
			Folder: llama.Folder, Memory: memory(), Own: come,
			By: func(job providers.Job, f hub.File) *local.Kept {
				engine := local.Engines(f)
				if job == providers.Says {
					engine = "audiocpp-server"
				}
				if k, is := kept(engine, o.Folder, self); is {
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
	return &local.Kept{Folder: filepath.Join(folder, "models"), Engine: engine, Guard: []string{self, guards}, By: []string{"--backend", "metal"}}, err == nil && folder != ""
}

// comes is the model of this Mac that does a job: this one, or another that they got and chose.
// How it comes is told on show, and what goes wrong with it in the log too.
func comes(who *providers.Set, job providers.Job, name string, usual hub.File, without string, takes func(hub.File) int64, run func(context.Context, hub.File, func(at int64, waits error)) error) shell.Model {
	return shell.Model{Job: job, Name: name, Size: usual.Whole(), Without: without, Run: func(ctx context.Context, told func(at, of int64, waits error)) error {
		return who.While(ctx, job, func(ctx context.Context, model string) error {
			of := usual
			if theirs, is := who.Chosen().File(job, model); is {
				of = theirs
			} else if name == "" { // nothing comes for it by itself
				<-ctx.Done()
				return nil
			}
			all := takes(of)
			defer told(all, all, nil) // nobody waits for the rest of it while it is not wanted
			waited := false
			err := run(ctx, of, func(at int64, waits error) {
				if waits != nil && !waited {
					fmt.Fprintln(os.Stderr, of.Name, "waits:", waits)
				}
				waited = waits != nil
				told(at, all, waits)
			})
			if err != nil && ctx.Err() == nil {
				fmt.Fprintln(os.Stderr, of.Name, "does not come:", err)
			}
			return err
		})
	}}
}

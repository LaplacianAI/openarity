package local

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
)

var (
	// forWhisper is what the files for whisper.cpp are called, and forLlama those for llama.cpp.
	// Of a model in parts, or the part of one that sees or hears (forSound), none runs by itself.
	forWhisper = regexp.MustCompile(`(?i)^ggml-.*\.bin$`)
	forLlama   = regexp.MustCompile(`(?i)\.gguf$`)
	forSound   = regexp.MustCompile(`(?i)^mmproj.*\.gguf$`)
	noModel    = regexp.MustCompile(`(?i)^mmproj|-\d{5}-of-\d{5}|encoder|silero|-vad`)
	torch      = regexp.MustCompile(`(?i)\.(?:safetensors|pt|pth|ckpt)$|pytorch_model.*\.bin$`)
	// usual is what a page says of a model whose files may well run here, or once they are made anew.
	usual = regexp.MustCompile(`(?i)^(?:transformers|pytorch|safetensors|gguf|ggml|llama[-_.]?cpp|whisper(?:[-_.]?cpp)?|openai-whisper|mistral-common|peft|unsloth)$`)
	// hurried are those that are made to take less time, as far as their names tell.
	hurried = regexp.MustCompile(`(?i)turbo|distil`)
	// rounded is how a file says how exact its numbers are.
	rounded = regexp.MustCompile(`(?i)[-_.](?:i?q\d\w*|b?f16|f32)$`)
)

// Runs is which files of a repository do a job on this computer, the biggest first. With
// none, why says it as people are told.
func Runs(job providers.Job, r hub.Repo) (files []hub.File, why string) {
	if job == providers.Says { // of these it runs one kind alone, which stands on the list
		return nil, "What reads out here is on the list already. No other runs yet."
	}
	var sounds []hub.File
	for _, f := range r.Files {
		if forSound.MatchString(path.Base(f.Name)) {
			sounds = append(sounds, f)
		}
	}
	for _, f := range r.Files {
		switch name := path.Base(f.Name); {
		case noModel.MatchString(name):
		case job == providers.Hears && forWhisper.MatchString(name), job != providers.Hears && r.Decides != "" && forLlama.MatchString(name):
			files = append(files, f)
		case job == providers.Hears && r.Decides == "" && len(sounds) > 0 && forLlama.MatchString(name):
			f.Part = partOf(f, sounds)
			files = append(files, f)
		}
	}
	slices.SortStableFunc(files, func(a, b hub.File) int { return cmp.Compare(b.Size, a.Size) })
	has := func(kind *regexp.Regexp) bool {
		return slices.ContainsFunc(r.Files, func(f hub.File) bool { return kind.MatchString(f.Name) })
	}
	switch {
	case len(files) > 0:
		return files, ""
	case job == providers.Hears && r.By != "" && !usual.MatchString(r.By):
		return nil, "It is made for “" + r.By + "”, and this app has no such engine. Run it on a server, and choose “Your gateway”."
	case job == providers.Hears && has(torch):
		return nil, "It has PyTorch files alone. This computer runs GGUF files, or Whisper’s own. Run it on a server, and choose “Your gateway”."
	case job == providers.Hears && has(forLlama):
		return nil, "It has GGUF files, and none of them is the part for sound. That is called mmproj-….gguf."
	case job == providers.Hears:
		return nil, "It has no GGUF file that hears, and none made for whisper.cpp. These are called ggml-….bin."
	case r.Speaks:
		return nil, "It is a model to chat with. Small decisions take one that gives chances, such as qev or Kev."
	case r.Decides != "":
		return nil, "It has no GGUF file in one part, which is what runs here."
	default:
		return nil, "It is no GGUF file of a model that gives chances, such as qev or Kev."
	}
}

// partOf is which part belongs to a model: one in the same folder, that is called most like it. Of
// these it is the smallest, which is no worse at hearing.
func partOf(f hub.File, parts []hub.File) *hub.File {
	called := func(name string) string {
		name = strings.TrimSuffix(strings.ToLower(path.Base(name)), ".gguf")
		return strings.TrimLeft(strings.TrimPrefix(rounded.ReplaceAllString(name, ""), "mmproj"), "-_.")
	}
	like := func(p hub.File) (n int) {
		a, b := called(f.Name), called(p.Name)
		for n < min(len(a), len(b)) && a[n] == b[n] {
			n++
		}
		if path.Dir(p.Name) == path.Dir(f.Name) {
			n += 1 << 10
		}
		return n
	}
	best := slices.MinFunc(parts, func(a, b hub.File) int { return cmp.Or(cmp.Compare(like(b), like(a)), cmp.Compare(a.Size, b.Size)) })
	return &best
}

// Heads is how much of a file for whisper.cpp tells what it is.
const Heads = 48

// Whispers is whether a file that begins like this runs in whisper.cpp, and whether it knows
// English alone.
func Whispers(begins []byte) (english bool, err error) {
	no := errors.New("it is called as a Whisper file, and is none that whisper.cpp takes")
	if len(begins) < Heads || string(begins[:4]) != "lmgg" {
		return false, no
	}
	n := func(at int) uint32 { return binary.LittleEndian.Uint32(begins[4+4*at:]) }
	words, hears, layers, tones := n(0), n(1), n(4), n(9)
	if words < 51864 || words > 51866 || hears != 1500 || layers < 1 || layers > 64 || tones != 80 && tones != 128 {
		return false, no
	}
	return words == 51864, nil
}

// HeadsOfSound is how much of a model's part tells whether it is for sound.
const HeadsOfSound = 64 << 10

// Sounds is whether a part that begins like this is for sound: others are for pictures.
func Sounds(begins []byte) bool {
	const says = "clip.has_audio_encoder"
	i := bytes.Index(begins, []byte(says))
	if len(begins) < 4 || string(begins[:4]) != "GGUF" || i < 0 || len(begins) < i+len(says)+5 {
		return false
	}
	is := begins[i+len(says):] // of which kind it is (7 is a yes or no), and then that
	return binary.LittleEndian.Uint32(is) == 7 && is[4] == 1
}

// Fits is the file to take of some that run, the biggest first: the biggest that takes no
// more than an eighth of the memory, of those that take less time where there are any, or else
// the smallest.
func Fits(files []hub.File, memory int64) hub.File {
	fits := func(f hub.File) bool { return f.Whole() <= memory/8 }
	i := slices.IndexFunc(files, func(f hub.File) bool { return fits(f) && hurried.MatchString(f.Name) })
	if i < 0 {
		i = slices.IndexFunc(files, fits)
	}
	if i < 0 {
		i = len(files) - 1
	}
	return files[i]
}

// AtHome is whether a licence lets nobody use it at work, as far as its name tells.
func AtHome(licence string) bool { return strings.Contains("-"+strings.ToLower(licence)+"-", "-nc-") }

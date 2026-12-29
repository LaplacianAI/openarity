package local

import (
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
	// Of a model in parts, or the part of one that sees, none runs by itself.
	forWhisper = regexp.MustCompile(`(?i)^ggml-.*\.bin$`)
	forLlama   = regexp.MustCompile(`(?i)\.gguf$`)
	noModel    = regexp.MustCompile(`(?i)^mmproj|-\d{5}-of-\d{5}|encoder|silero|-vad`)
	torch      = regexp.MustCompile(`(?i)\.(?:safetensors|pt|pth|ckpt)$|pytorch_model.*\.bin$`)
	// hurried are those that are made to take less time, as far as their names tell.
	hurried = regexp.MustCompile(`(?i)turbo|distil`)
)

// Runs is which files of a repository do a job on this computer, the biggest first. With
// none, why says it as people are told.
func Runs(job providers.Job, r hub.Repo) (files []hub.File, why string) {
	kind := forLlama
	if job == providers.Hears {
		kind = forWhisper
	}
	if job == providers.Hears || r.Decides != "" {
		for _, f := range r.Files {
			if name := path.Base(f.Name); kind.MatchString(name) && !noModel.MatchString(name) {
				files = append(files, f)
			}
		}
	}
	slices.SortStableFunc(files, func(a, b hub.File) int { return cmp.Compare(b.Size, a.Size) })
	has := func(kind *regexp.Regexp) bool {
		return slices.ContainsFunc(r.Files, func(f hub.File) bool { return kind.MatchString(f.Name) })
	}
	switch {
	case len(files) > 0:
		return files, ""
	case job == providers.Hears && has(torch):
		return nil, "It has PyTorch files. Hearing runs Whisper files made for whisper.cpp, which are called ggml-….bin."
	case job == providers.Hears:
		return nil, "It has no Whisper file made for whisper.cpp. These are called ggml-….bin."
	case r.Speaks:
		return nil, "It is a model to chat with. Small decisions take one that gives chances, such as qev or Kev."
	case r.Decides != "":
		return nil, "It has no GGUF file in one part, which is what runs here."
	default:
		return nil, "It is no GGUF file of a model that gives chances, such as qev or Kev."
	}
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

// Fits is the file to take of some that run, the biggest first: the biggest that takes no
// more than an eighth of the memory, of those that take less time where there are any, or else
// the smallest.
func Fits(files []hub.File, memory int64) hub.File {
	fits := func(f hub.File) bool { return f.Size <= memory/8 }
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

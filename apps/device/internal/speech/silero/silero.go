// Package silero tells a voice from any other sound, by the small model of the same name
// (github.com/snakers4/silero-vad, MIT). It is worked out here, in Go, so it is the same on every
// system and takes no engine.
package silero

import (
	_ "embed" // the model
	"encoding/binary"
	"errors"
	"math"
	"sync"
)

const (
	// Window is how many samples it goes over at a time, at 16000 a second: 32 ms.
	Window = 512
	before = 64 // and how many of those before it

	basis, hop = 256, 128 // what a tone is told by, and how far that goes on each time
	tones      = 129
	cells      = 128 // what it remembers
)

// file is the model as whisper.cpp has it: ggml-org/whisper-vad at 9ffd54a1, ggml-silero-v6.2.0.bin.
//
//go:embed silero-v6.2.0.bin
var file []byte

// layer goes over sound in three steps of its time at once. Its weights stand as out, in, time.
type layer struct {
	in, out, stride int
	weight, bias    []float32
}

type model struct {
	sines     []float32 // 2*tones of them, each basis long
	layers    [4]layer
	fromSound []float32 // 4*cells by cells
	fromPast  []float32
	bias      []float32 // of both
	last      []float32
	lastBias  float32
}

// loaded is the model, read once.
var loaded = sync.OnceValues(func() (*model, error) { return read(file) })

var errNone = errors.New("this is not the model that tells a voice")

// read takes the model apart: how it is built, and then each of its parts with a name.
func read(b []byte) (m *model, err error) {
	defer func() {
		if recover() != nil { // it ends too soon
			m, err = nil, errNone
		}
	}()
	n := func() int { v := int(int32(binary.LittleEndian.Uint32(b))); b = b[4:]; return v } //nolint:gosec // its bits
	if string(b[:4]) != "lmgg" {
		return nil, errNone
	}
	b = b[4:]
	b = b[n():] // what it is called
	b = b[3*4:] // its version
	if n() != Window || n() != before {
		return nil, errNone
	}
	const first = "_model."
	parts := map[string][]float32{}
	for at := range b { // what stands between is how large its parts are, which is known here
		if string(b[at:at+len(first)]) == first {
			b = b[at-3*4-dims(b, at)*4:]
			break
		}
	}
	for len(b) > 0 {
		sides, name, kind, size := n(), n(), n(), 1
		for range sides {
			size *= n()
		}
		called := string(b[:name])
		b = b[name:]
		all := make([]float32, size)
		for i := range all {
			if kind == 1 {
				all[i], b = half(binary.LittleEndian.Uint16(b)), b[2:]
			} else {
				all[i], b = math.Float32frombits(binary.LittleEndian.Uint32(b)), b[4:]
			}
		}
		parts[called] = all
	}
	of := func(name string, size int) []float32 {
		if len(parts["_model."+name]) != size {
			panic(name)
		}
		return parts["_model."+name]
	}
	m = &model{
		sines: of("stft.forward_basis_buffer", 2*tones*basis), fromSound: of("decoder.rnn.weight_ih", 4*cells*cells), fromPast: of("decoder.rnn.weight_hh", 4*cells*cells),
		bias: of("decoder.rnn.bias_ih", 4*cells), last: of("decoder.decoder.2.weight", cells), lastBias: of("decoder.decoder.2.bias", 1)[0],
	}
	for i, more := range of("decoder.rnn.bias_hh", 4*cells) {
		m.bias[i] += more
	}
	for i, l := range []layer{{in: tones, out: 128, stride: 1}, {in: 128, out: 64, stride: 2}, {in: 64, out: 64, stride: 2}, {in: 64, out: 128, stride: 1}} {
		name := "encoder." + string(rune('0'+i)) + ".reparam_conv."
		l.weight, l.bias = of(name+"weight", l.out*l.in*3), of(name+"bias", l.out)
		m.layers[i] = l
	}
	return m, nil
}

// dims is how many sides the part has whose name stands at a place.
func dims(b []byte, at int) int {
	for sides := range 5 {
		if from := at - (3+sides)*4; int(binary.LittleEndian.Uint32(b[from:])) == sides && binary.LittleEndian.Uint32(b[from+8:]) < 2 {
			return sides
		}
	}
	panic("a part with no size")
}

// half is a number of 16 bits.
func half(h uint16) float32 {
	sign, power, rest := float64(1-2*int(h>>15)), int(h>>10&31), float64(h&1023)
	if power == 0 {
		return float32(sign * math.Ldexp(rest, -24))
	}
	return float32(sign * math.Ldexp(1024+rest, power-25))
}

// over is what a layer makes of some steps of time, each of them l.in long.
func (l layer) over(from [][]float32) (to [][]float32) {
	for at := 0; at < len(from); at += l.stride {
		out := make([]float32, l.out)
		for o := range out {
			sum, w := l.bias[o], l.weight[o*l.in*3:(o+1)*l.in*3]
			for t := range 3 {
				if when := at + t - 1; when >= 0 && when < len(from) {
					for i, v := range from[when] {
						sum += v * w[3*i+t]
					}
				}
			}
			out[o] = max(0, sum)
		}
		to = append(to, out)
	}
	return to
}

// Voice listens to one sound, from its start on.
type Voice struct {
	m         *model
	past      [before]float32
	out, cell [cells]float32
}

// New listens to a sound that begins now.
func New() (*Voice, error) {
	m, err := loaded()
	if err != nil {
		return nil, err
	}
	return &Voice{m: m}, nil
}

// Hears is how likely somebody talks in the next Window samples, which go from -1 to 1.
func (v *Voice) Hears(sound []float32) float32 {
	all := make([]float32, before+Window+before)
	copy(all, v.past[:])
	copy(all[before:], sound[:Window])
	end := before + Window
	for i := range before { // and after it the same once more, backwards
		all[end+i] = all[end-2-i]
	}
	copy(v.past[:], sound[Window-before:Window])
	var steps [][]float32
	for at := 0; at+basis <= len(all); at += hop {
		loud := make([]float32, tones)
		for t := range loud {
			var a, b float32
			for i, s := range all[at : at+basis] {
				a += s * v.m.sines[t*basis+i]
				b += s * v.m.sines[(t+tones)*basis+i]
			}
			loud[t] = float32(math.Sqrt(float64(a*a + b*b)))
		}
		steps = append(steps, loud)
	}
	for _, l := range v.m.layers {
		steps = l.over(steps)
	}
	return v.remembers(steps[0])
}

// remembers goes on from what it heard before (an LSTM), and says how likely it is a voice.
func (v *Voice) remembers(in []float32) float32 {
	var gates [4 * cells]float32
	for g := range gates {
		sum := v.m.bias[g]
		a, b := v.m.fromSound[g*cells:(g+1)*cells], v.m.fromPast[g*cells:(g+1)*cells]
		for i := range cells {
			sum += in[i]*a[i] + v.out[i]*b[i]
		}
		gates[g] = sum
	}
	sum := v.m.lastBias
	for i := range cells {
		v.cell[i] = sigmoid(gates[cells+i])*v.cell[i] + sigmoid(gates[i])*float32(math.Tanh(float64(gates[2*cells+i])))
		v.out[i] = sigmoid(gates[3*cells+i]) * float32(math.Tanh(float64(v.cell[i])))
		sum += max(0, v.out[i]) * v.m.last[i]
	}
	return sigmoid(sum)
}

func sigmoid(x float32) float32 { return float32(1 / (1 + math.Exp(-float64(x)))) }

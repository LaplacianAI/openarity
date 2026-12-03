package runtime

import (
	"context"
	"hash/fnv"
	"math"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/graph"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// benchDims is the width of a hashed bag of words.
const benchDims = 512

// benchIndex is the graph for the bench: the tools as hashed bags of words,
// ranked by cosine. Free, deterministic, and the same in every arm; the
// graph tool around it is the brain's own.
type benchIndex struct {
	rows    []db.ListGrantedMCPToolsRow
	vectors map[uuid.UUID][]float32
}

func newBenchIndex(rows []db.ListGrantedMCPToolsRow) *benchIndex {
	ix := &benchIndex{rows: rows, vectors: make(map[uuid.UUID][]float32, len(rows))}
	for _, r := range rows {
		ix.vectors[r.ID] = benchEmbed(r.Name + " " + r.Description)
	}
	return ix
}

func (*benchIndex) Model() string { return "hashed-words" }

func (*benchIndex) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i] = benchEmbed(t)
	}
	return out, nil
}

func (ix *benchIndex) Search(_ context.Context, _ uuid.UUID, s graph.Search) ([]graph.Hit, error) {
	if !slices.Contains(s.Kinds, graph.KindTool) {
		return nil, nil
	}
	var hits []graph.Hit
	for _, r := range ix.rows {
		if !slices.Contains(s.Reach.Tools, r.ID) {
			continue
		}
		score := benchCosine(s.Vector, ix.vectors[r.ID])
		if score <= 0 {
			continue
		}
		hits = append(hits, graph.Hit{Kind: graph.KindTool, ID: r.ID, Name: r.Name, Description: r.Description, Score: score})
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if s.Limit > 0 && len(hits) > s.Limit {
		hits = hits[:s.Limit]
	}
	return hits, nil
}

// benchEmbed is text as a unit vector of hashed words: split at anything
// that is not a letter or digit, lowercased, a plural's s dropped.
func benchEmbed(text string) []float32 {
	v := make([]float32, benchDims)
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for _, w := range words {
		if len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") {
			w = strings.TrimSuffix(w, "s")
		}
		h := fnv.New32a()
		_, _ = h.Write([]byte(w))
		v[h.Sum32()%benchDims]++
	}
	var norm float64
	for _, x := range v {
		norm += float64(x * x)
	}
	if norm == 0 {
		return v
	}
	n := float32(math.Sqrt(norm))
	for i := range v {
		v[i] /= n
	}
	return v
}

func benchCosine(a, b []float32) float64 {
	var dot float64
	for i := range min(len(a), len(b)) {
		dot += float64(a[i] * b[i])
	}
	return dot
}

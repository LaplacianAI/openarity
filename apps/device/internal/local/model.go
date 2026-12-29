// Package local is the models that run on this computer: how each is got and kept running,
// and how it is asked.
package local

import (
	"context"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/providers/offer"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers/systemone"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// Model is a small model that decides (understand.Model), by an engine on this computer.
type Model struct {
	Engine *Engine
	Name   string
}

const (
	askIn      = 10 * time.Second // whoever asks waits less
	answerMost = 1 << 20          // bytes

	who = "the small model"
)

// Ask is how likely each answer to a question is, as things stand.
func (m *Model) Ask(ctx context.Context, state understand.Facts, q understand.Question) (map[string]float64, error) {
	ctx, done := context.WithTimeout(ctx, askIn)
	defer done()
	by, err := m.Engine.Client(ctx)
	if err != nil {
		return nil, err
	}
	req, err := systemone.Request(ctx, "http://engine/v1/systemone", m.Name, state, q)
	if err != nil {
		return nil, err
	}
	var out systemone.Answer
	if err := (offer.Access{By: by}).Ask(who, req, &out); err != nil {
		return nil, err
	}
	return out.Of(who, q)
}

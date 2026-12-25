// Package local is the small model that decides: how it is asked, wherever it runs,
// and how it is kept running on this computer.
package local

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// Model is a small model that decides (understand.Model): on this computer, where
// it has an Engine, or else at an address. Both take the same request.
type Model struct {
	Engine *Engine
	// Address is what comes before /v1, where there is no Engine, and Key what
	// opens it, if it takes one.
	Address, Key string
	Name         string
}

const (
	askIn      = 10 * time.Second // whoever asks waits less
	answerMost = 1 << 20          // bytes
)

// Ask is how likely each answer to a question is, as things stand.
func (m *Model) Ask(ctx context.Context, state understand.Facts, q understand.Question) (map[string]float64, error) {
	ctx, done := context.WithTimeout(ctx, askIn)
	defer done()
	address := strings.TrimRight(m.Address, "/")
	if m.Engine != nil {
		var err error
		if address, err = m.Engine.Address(ctx); err != nil {
			return nil, err
		}
	}
	kind := "choice"
	if slices.ContainsFunc(q.Answers, func(a understand.Fact) bool { return a.Name == "true" }) {
		kind = "noul" // a yes or a no, which has one number
	}
	body, err := json.Marshal(understand.Facts{{Name: "model", Is: m.Name}, {Name: "state", Is: state}, {Name: "questions", Is: understand.Facts{
		{Name: "q", Is: understand.Facts{{Name: "type", Is: kind}, {Name: "instructions", Is: q.Text}, {Name: "criteria", Is: q.Answers}}},
	}}})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address+"/v1/systemone", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if m.Key != "" {
		req.Header.Set("Authorization", "Bearer "+m.Key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the small model cannot be reached: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out struct {
		Answers map[string]struct {
			Noul          *float64           `json:"noul"`
			Probabilities map[string]float64 `json:"probabilities"`
		} `json:"answers"`
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the small model answered %s", resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, answerMost)).Decode(&out); err != nil {
		return nil, fmt.Errorf("the small model's answer makes no sense: %w", err)
	}
	a := out.Answers["q"]
	if a.Noul != nil {
		return map[string]float64{"true": *a.Noul, "false": 1 - *a.Noul}, nil
	}
	if len(a.Probabilities) == 0 {
		return nil, fmt.Errorf("the small model did not answer")
	}
	return a.Probabilities, nil
}

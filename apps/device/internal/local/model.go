// Package local is the small model that decides: how it is asked, wherever it runs,
// and how it is kept running on this computer.
package local

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// Model is a small model that decides (understand.Model): on this computer, where
// it has an Engine, or else at an address. Both take the same request.
type Model struct {
	Engine *Engine
	// Address is what comes before /v1, where there is no Engine, and Key what
	// opens it, if it takes one. What they said and what is in front of them goes
	// there, so it is over https, or on this computer.
	Address, Key string
	Name         string
}

const (
	askIn      = 10 * time.Second // whoever asks waits less
	answerMost = 1 << 20          // bytes
)

// away asks a model elsewhere. It follows no redirect: what it sends is for whoever
// they chose.
var away = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// Ask is how likely each answer to a question is, as things stand.
func (m *Model) Ask(ctx context.Context, state understand.Facts, q understand.Question) (map[string]float64, error) {
	ctx, done := context.WithTimeout(ctx, askIn)
	defer done()
	by, address, err := m.where(ctx)
	if err != nil {
		return nil, err
	}
	kind := "choice"
	if q.YesOrNo {
		kind = "noul" // which has one number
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
	resp, err := by.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the small model cannot be reached: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the small model answered %s", resp.Status)
	}
	return read(resp.Body, q)
}

// where is who to ask, and where.
func (m *Model) where(ctx context.Context) (*http.Client, string, error) {
	if m.Engine != nil {
		by, err := m.Engine.Client(ctx)
		return by, "http://engine", err
	}
	u, err := url.Parse(m.Address)
	if err != nil || u.Hostname() == "" {
		return nil, "", fmt.Errorf("%q is no address of a small model", m.Address)
	}
	ip := net.ParseIP(u.Hostname())
	if here := u.Hostname() == "localhost" || ip != nil && ip.IsLoopback(); u.Scheme != "https" && (u.Scheme != "http" || !here) {
		return nil, "", fmt.Errorf("a small model at %s has to be reached over https", u.Hostname())
	}
	return away, strings.TrimRight(m.Address, "/"), nil
}

// read is the answer: how likely each of those that were asked for is. Less than
// that is no answer.
func read(body io.Reader, q understand.Question) (map[string]float64, error) {
	var out struct {
		Answers map[string]struct {
			Noul          *float64           `json:"noul"`
			Probabilities map[string]float64 `json:"probabilities"`
		} `json:"answers"`
	}
	if err := json.NewDecoder(io.LimitReader(body, answerMost)).Decode(&out); err != nil {
		return nil, fmt.Errorf("the small model's answer makes no sense: %w", err)
	}
	likely := out.Answers["q"].Probabilities
	if is := out.Answers["q"].Noul; is != nil {
		likely = map[string]float64{understand.Yes: *is, understand.No: 1 - *is}
	}
	for _, a := range q.Answers {
		if how, ok := likely[a.Name]; !ok || how < 0 || how > 1 {
			return nil, fmt.Errorf("the small model does not say how likely %q is", a.Name)
		}
	}
	return likely, nil
}

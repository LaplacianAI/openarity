package main

import (
	"context"
	"errors"
	"net/http"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api/channels"
	"github.com/LaplacianAI/openarity/apps/brain/internal/config"
	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/agent/models/openaicompat"
)

// models asks the model gateway, for a name that somebody chooses.
type models struct {
	clients  agent.ClientFactory
	endpoint agent.Endpoint
}

// newModels is nil where this process was given no gateway: a name is kept as it is
// then, as an agent's is.
func newModels(cfg *config.Config) channels.Models {
	if cfg.LLMBaseURL == "" {
		return nil
	}
	return models{openaicompat.Factory(), agent.Endpoint{BaseURL: cfg.LLMBaseURL, APIKey: cfg.LLMAPIKey}}
}

// Answers is whether a model says anything. What it says is of no matter, and one that
// thinks first has room for it.
func (m models) Answers(ctx context.Context, model string) error {
	client, err := m.clients(m.endpoint)
	if err != nil {
		return err
	}
	_, err = client.Complete(ctx, agent.Request{
		Model:    agent.ModelRef{Name: model, MaxTokens: 1024},
		Messages: []agent.Message{{Role: agent.RoleUser, Content: []agent.Content{{Type: agent.ContentText, Text: "Answer with one word: yes"}}}},
	})
	var no *agent.ModelError
	if errors.As(err, &no) && no.Status < http.StatusInternalServerError && no.Status != http.StatusTooManyRequests && no.Status != http.StatusRequestTimeout {
		return channels.ModelRefused(no.Error())
	}
	return err
}

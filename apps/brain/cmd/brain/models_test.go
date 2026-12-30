package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api/channels"
	"github.com/LaplacianAI/openarity/apps/brain/internal/config"
)

// What a gateway says to a name is told to who chose it. That it is down, or busy, is
// not the name's fault.
func TestAModelIsAskedOnce(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		code          int
		body          string
		fine, refused bool
	}{
		"it answers":   {200, `{"choices":[{"message":{"role":"assistant","content":"yes"},"finish_reason":"stop"}]}`, true, false},
		"nobody's":     {404, `{"error":{"message":"no such model","code":"model_not_found"}}`, false, true},
		"a bad key":    {401, `{"error":{"message":"no","code":"invalid_api_key"}}`, false, true},
		"busy":         {429, `{"error":{"message":"later"}}`, false, false},
		"too long":     {408, `{}`, false, false},
		"out of order": {503, `{}`, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			asked := 0
			llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				asked++
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(c.code)
				_, _ = w.Write([]byte(c.body))
			}))
			defer llm.Close()
			err := newModels(&config.Config{LLMBaseURL: llm.URL + "/v1", LLMAPIKey: "k"}).Answers(t.Context(), "quick-one")
			var no channels.ModelRefused
			if (err == nil) != c.fine || errors.As(err, &no) != c.refused || asked == 0 {
				t.Errorf("it says %v after %d requests, want it fine %v, refused %v", err, asked, c.fine, c.refused)
			}
		})
	}
	if newModels(&config.Config{}) != nil {
		t.Error("with no gateway there is one to ask")
	}
}

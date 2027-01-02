package searxng

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/LaplacianAI/openarity/apps/brain/internal/websearch"
)

type searcher struct {
	base   string
	client *http.Client
}

func New(base string, client *http.Client) websearch.Searcher {
	return searcher{base: base, client: client}
}

func (s searcher) Search(ctx context.Context, q string, n int) ([]websearch.Hit, error) {
	endpoint, err := url.JoinPath(s.base, "search")
	if err != nil {
		return nil, err
	}
	query := url.Values{"q": {q}, "format": {"json"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	body, err := websearch.Fetch(s.client, websearch.Searxng, req)
	if err != nil {
		return nil, err
	}

	var r struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"results"`
		// Each is an engine's name and why it did not answer.
		Unresponsive [][]string `json:"unresponsive_engines"`
	}
	if err := websearch.Decode(websearch.Searxng, body, &r); err != nil {
		return nil, err
	}
	if len(r.Results) == 0 && len(r.Unresponsive) > 0 {
		return nil, blocked(r.Unresponsive)
	}
	hits := make([]websearch.Hit, 0, min(max(n, 0), len(r.Results)))
	for _, x := range r.Results[:min(max(n, 0), len(r.Results))] {
		hits = append(hits, websearch.Hit{Title: x.Title, URL: x.URL, Snippet: x.Content})
	}
	return hits, nil
}

// blocked is a search that found nothing while engines did not answer. They
// block an address that asks too much, each for minutes, and SearXNG then
// answers 200 with an empty list: read as no results, an agent reports that
// there is nothing to find.
func blocked(engines [][]string) error {
	said := make([]string, 0, len(engines))
	for _, e := range engines {
		said = append(said, strings.Join(e, ": "))
	}
	return fmt.Errorf("the search did not work: %s's engines did not answer (%s). This does not mean that there are "+
		"no results. Other words will not help now; open pages you know of instead, and say in your answer that web "+
		"search was not working", websearch.Searxng, strings.Join(said, "; "))
}

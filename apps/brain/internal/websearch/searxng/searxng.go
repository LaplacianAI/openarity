package searxng

import (
	"context"
	"encoding/json"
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
		Unresponsive []engine `json:"unresponsive_engines"`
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

// What an error repeats of the engines that did not answer, as an instance's
// words are its own.
const (
	maxEngines = 10
	maxSaid    = 100 // runes of each
)

// blocked is a search that found nothing while some engines did not answer.
// They block an address that asks too much, each for minutes, and SearXNG then
// answers 200 with an empty list: read as no results, an agent reports that
// there is nothing to find. The others may have found nothing, so it does not
// say that the search is down.
func blocked(engines []engine) error {
	said := make([]string, 0, maxEngines+1)
	for _, e := range engines[:min(len(engines), maxEngines)] {
		said = append(said, string(e))
	}
	if more := len(engines) - maxEngines; more > 0 {
		said = append(said, fmt.Sprintf("and %d more", more))
	}
	return fmt.Errorf("nothing was found, but these of %s's engines did not answer: %s. Results may be missing, so this "+
		"does not show that there is nothing to find. Try other words once at most; if that finds nothing too, go on "+
		"without the search, and say in your answer that some search engines did not answer",
		websearch.Searxng, strings.Join(said, "; "))
}

// engine is one that did not answer and why, on one line: a pair, as SearXNG
// sends them, or anything else as it stands, which is no reason to lose the
// results that came with it.
type engine string

func (e *engine) UnmarshalJSON(raw []byte) error {
	said := string(raw)
	var pair []string
	if json.Unmarshal(raw, &pair) == nil {
		said = strings.Join(pair, ": ")
	}
	r := []rune(strings.Join(strings.Fields(said), " "))
	if len(r) > maxSaid {
		r = append(r[:maxSaid], '…')
	}
	*e = engine(r)
	return nil
}

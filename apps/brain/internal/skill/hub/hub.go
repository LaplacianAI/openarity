package hub

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/LaplacianAI/openarity/apps/brain/internal/skill"
	"github.com/LaplacianAI/openarity/apps/brain/internal/skill/builtin"
)

var (
	ErrInvalid     = errors.New("not a skill source")
	ErrUnavailable = errors.New("the source could not be reached")
)

type Import struct {
	Kind    string
	Ref     string
	SHA     string
	Entries []skill.Entry
}

type Hub struct {
	GitHub GitHub
	Zips   Zips
	Token  func(context.Context) (string, error)
}

func (h Hub) Fetch(ctx context.Context, source string) (Import, error) {
	switch {
	case strings.HasPrefix(source, builtin.Prefix):
		return fetchBuiltin(source)
	case strings.HasPrefix(source, "github:"):
		return h.fetchGitHub(ctx, source)
	case strings.HasPrefix(strings.ToLower(source), "https://"):
		return h.fetchZip(ctx, source)
	default:
		return Import{}, fmt.Errorf("%w: a source is github:owner/repo/path@ref, the https:// address of a zip, or builtin:<name>", ErrInvalid)
	}
}

// fetchBuiltin reads a skill the brain ships, with no network. Its SHA is the
// shipped version's, so a sync after an upgrade replaces it.
func fetchBuiltin(source string) (Import, error) {
	name, _ := builtin.Parse(source)
	s, ok := builtin.Find(name)
	if !ok {
		var names []string
		for _, b := range builtin.All() {
			names = append(names, b.Name)
		}
		return Import{}, fmt.Errorf("%w: there is no built-in skill %q; there are %s",
			ErrInvalid, name, strings.Join(names, ", "))
	}
	return Import{Kind: builtin.Kind, Ref: s.Source(), SHA: s.SHA, Entries: s.Entries()}, nil
}

func (h Hub) fetchGitHub(ctx context.Context, source string) (Import, error) {
	src, err := ParseGitHub(source)
	if err != nil {
		return Import{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}

	g := h.GitHub
	if h.Token != nil {
		if g.Token, err = h.Token(ctx); err != nil {
			return Import{}, fmt.Errorf("%w: reading the GitHub token: %w", ErrUnavailable, err)
		}
	}

	sha, entries, err := g.Fetch(ctx, src)
	if err != nil {
		return Import{}, err
	}
	return Import{Kind: "github", Ref: src.String(), SHA: sha, Entries: entries}, nil
}

func (h Hub) fetchZip(ctx context.Context, source string) (Import, error) {
	address, err := ParseZipURL(source)
	if err != nil {
		return Import{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}

	sha, entries, err := h.Zips.Fetch(ctx, address)
	if err != nil {
		return Import{}, err
	}
	return Import{Kind: "url", Ref: address, SHA: sha, Entries: entries}, nil
}

type upstream struct{ r io.Reader }

func (u upstream) Read(p []byte) (int, error) {
	n, err := u.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		err = fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return n, err
}

func unreachable(err error) error {
	if errors.Is(err, ErrRefused) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrUnavailable, err)
}

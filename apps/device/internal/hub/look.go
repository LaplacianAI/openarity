package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Site is Hugging Face, by who goes there: with none it is as usual.
type Site struct{ By http.RoundTripper }

// Repo is what there is under a name there, as far as it tells whether it is of any use here.
type Repo struct {
	Files   []File   // the big ones, each at the version of today
	Licence string   // as it is called there: "mit", or none
	Speech  []string // the languages it says it is for, by their first letters
	Asks    bool     // it wants them to agree to its terms first, with an account there
	Decides string   // which kind of model that decides it is (decision_type), or none
	Speaks  bool     // it is one to talk with
	Hears   bool     // it says that it is one that hears
	By      string   // what it says that runs it, as "audio.cpp", or none
}

const (
	lookIn   = 15 * time.Second
	lookMost = 8 << 20 // bytes: one with thousands of files takes one
)

// ErrNone is that there is nothing under a name that anybody may see.
var ErrNone = errors.New("there is no such model on Hugging Face, or it is not public")

// Look asks what there is under a name (Named). Nothing of the model comes with that.
func (s Site) Look(ctx context.Context, repo string) (Repo, error) {
	ctx, end := context.WithTimeout(ctx, lookIn)
	defer end()
	body, err := s.some(ctx, "/api/models/"+repo+"?blobs=true", "", lookMost)
	if err != nil {
		return Repo{}, err
	}
	var is struct {
		Sha   string
		Gated any    // "auto" or "manual", or false
		Does  string `json:"pipeline_tag"`
		By    string `json:"library_name"`
		Card  struct {
			Licence  any `json:"license"` // one, or several
			Language any // so is this
		} `json:"cardData"`
		GGUF struct {
			Decides string `json:"decision_type"`
			Speaks  string `json:"chat_template"`
		}
		Siblings []struct {
			Name string `json:"rfilename"`
			Size int64
			LFS  struct{ SHA256 string }
		}
	}
	if err := json.Unmarshal(body, &is); err != nil || !version.MatchString(is.Sha) {
		return Repo{}, errOther
	}
	r := Repo{Asks: is.Gated != nil && is.Gated != false, Decides: is.GGUF.Decides, Speaks: is.GGUF.Speaks != "", Hears: is.Does == "automatic-speech-recognition"}
	r.Licence = strings.Join(all(is.Card.Licence), ", ")
	r.Speech = all(is.Card.Language)
	if library.MatchString(is.By) {
		r.By = is.By
	}
	for _, f := range is.Siblings { // what is small has no sum, and is no model
		if sum.MatchString(f.LFS.SHA256) && f.Size > 0 && fs.ValidPath(f.Name) && !strings.ContainsFunc(f.Name, odd) {
			r.Files = append(r.Files, File{Repo: repo, Version: is.Sha, Name: f.Name, Size: f.Size, Sum: f.LFS.SHA256})
		}
	}
	return r, nil
}

// odd is a letter that no file has for a good reason: one that nobody sees, or that is more than
// a letter to a system, or to an engine that is told the name.
func odd(r rune) bool { return !unicode.IsPrint(r) || strings.ContainsRune(`\{}`, r) }

// all are the texts in what is one, or a list of them.
func all(is any) (texts []string) {
	switch is := is.(type) {
	case string:
		return []string{is}
	case []any:
		for _, one := range is {
			if text, ok := one.(string); ok {
				texts = append(texts, text)
			}
		}
	}
	return texts
}

// Find is what there is with some words in its name, what most people get first.
func (s Site) Find(ctx context.Context, words string, most int) ([]string, error) {
	ctx, end := context.WithTimeout(ctx, lookIn)
	defer end()
	body, err := s.some(ctx, "/api/models?"+url.Values{"search": {words}, "sort": {"downloads"}, "limit": {strconv.Itoa(most)}}.Encode(), "", lookMost)
	if err != nil {
		return nil, err
	}
	var is []struct{ ID string }
	if err := json.Unmarshal(body, &is); err != nil {
		return nil, errOther
	}
	var names []string
	for _, m := range is {
		if repo, _, ok := Named(m.ID); ok && len(names) < most {
			names = append(names, repo)
		}
	}
	return names, nil
}

var errOther = errors.New("Hugging Face says something else than what it has") //nolint:staticcheck // a name

var (
	version = regexp.MustCompile(`^[0-9a-f]{40}$`)
	sum     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	library = regexp.MustCompile(`^\w[\w.+-]{0,29}$`)
	part1   = regexp.MustCompile(`^\w[\w.-]{0,95}$`)
)

// Begins is how a file begins, up to so many bytes: that tells what it is.
func (s Site) Begins(ctx context.Context, f File, most int) ([]byte, error) {
	ctx, end := context.WithTimeout(ctx, lookIn)
	defer end()
	return s.some(ctx, f.at(), fmt.Sprintf("bytes=0-%d", most-1), int64(most))
}

// some is what stands at an address there, or a part of it, up to so many bytes.
func (s Site) some(ctx context.Context, at, part string, most int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, host+at, nil)
	if err != nil {
		return nil, err
	}
	if part != "" {
		req.Header.Set("Range", part)
	}
	resp, err := (&http.Client{Transport: s.By}).Do(req)
	if err != nil {
		return nil, errors.New("Hugging Face cannot be reached") //nolint:staticcheck // a name
	}
	defer func() { _ = resp.Body.Close() }()
	switch c := resp.StatusCode; {
	case c/100 == 2:
	case c == http.StatusUnauthorized || c == http.StatusForbidden || c == http.StatusNotFound:
		return nil, ErrNone
	default:
		return nil, fmt.Errorf("Hugging Face answers %s. Try again in a while", resp.Status) //nolint:staticcheck // a name
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, most))
	if err != nil {
		return nil, errors.New("Hugging Face broke off") //nolint:staticcheck // a name
	}
	return b, nil
}

// Page is where they can read about a file.
func Page(f File) string { return host + "/" + f.Repo }

// at is where a file is.
func (f File) at() string {
	return "/" + f.Repo + "/resolve/" + f.Version + (&url.URL{Path: "/" + f.Name}).EscapedPath()
}

// Named is which repository somebody means, and which file in it, if they name one:
// "owner/name", an address there, or "owner/name/a-file.bin".
func Named(text string) (repo, file string, ok bool) {
	text = strings.Trim(strings.TrimSpace(text), `"'<>`)
	for _, before := range []string{"https://", "http://", "www.", "huggingface.co/", "hf.co/"} {
		text = strings.TrimPrefix(text, before)
	}
	text, _, _ = strings.Cut(text, "?")
	text, _, _ = strings.Cut(text, "#")
	parts := strings.Split(strings.Trim(text, "/"), "/")
	if len(parts) < 2 || !part1.MatchString(parts[0]) || !part1.MatchString(parts[1]) || slices.Contains([]string{"datasets", "spaces", "collections", "models", "docs", "blog"}, parts[0]) {
		return "", "", false
	}
	rest := parts[2:]
	if len(rest) > 0 && slices.Contains([]string{"blob", "resolve", "raw", "tree"}, rest[0]) {
		rest = rest[min(2, len(rest)):] // and the version, which is that of today here
	}
	return parts[0] + "/" + parts[1], strings.Join(rest, "/"), true
}

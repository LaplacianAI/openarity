// Package hub gets the models that run on this computer, from Hugging Face.
package hub

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// File is one file there, at one version of it, so what it holds never changes.
type File struct {
	Repo    string `json:"repo"`    // "labqoat/qev-0.8b-GGUF"
	Version string `json:"version"` // a commit there
	Name    string `json:"name"`
	Size    int64  `json:"size"` // in bytes
	Sum     string `json:"sum"`  // its SHA-256, in hex
	// Part is another that it needs to be of use, as one that hears needs the part for sound.
	Part *File `json:"part,omitempty"`
}

// Whole is its size with its part.
func (f File) Whole() int64 {
	if f.Part != nil {
		return f.Size + f.Part.Whole()
	}
	return f.Size
}

// Seems is whether all of it is in a folder, with its part, by the size alone. That takes no time.
func (f File) Seems(folder string) bool {
	is, err := os.Stat(f.In(folder))
	return err == nil && is.Size() == f.Size && (f.Part == nil || f.Part.Seems(folder))
}

// ID is what a file is called among all there: "labqoat/qev-0.8b-GGUF/qev-0.8b-Q8_0.gguf".
func (f File) ID() string { return f.Repo + "/" + f.Name }

const (
	host = "https://huggingface.co"
	// quiet is how long nothing may come before it is asked for anew. waits is how long
	// that waits: longer each time, until something comes again.
	quiet     = 30 * time.Second
	waits     = time.Second
	waitsMost = time.Minute
	tells     = 250 * time.Millisecond // how often it is told how much is there
	// spare is what has to stay free on the disk. A full one harms more than this app.
	spare = 2e9
)

// ways are how a file is had: by who asks for it, and room for how much is free on the
// disk of a folder. Tests have others.
type ways struct {
	by   *http.Client
	room func(folder string) (int64, error)
}

// Get has a file in a folder, and gives its path. What came of it another time is kept,
// and it goes on from there. Where the network is away it waits for it, until ctx ends.
// told is given how many bytes are there, a few times a second, and why it waits as it
// does.
//
// It has its name there only once its sum was right, and that is looked at again each
// time: a disk may lose some of it later. Where all of it is there nobody is asked for
// anything.
//
// With one that has a part both come, the part first.
func Get(ctx context.Context, f File, folder string, told func(at int64, waits error)) (string, error) {
	return ways{&http.Client{}, free}.both(ctx, f, folder, told)
}

func (w ways) both(ctx context.Context, f File, folder string, told func(int64, error)) (string, error) {
	if f.Part == nil {
		return w.get(ctx, f, folder, told)
	}
	if _, err := w.get(ctx, *f.Part, folder, told); err != nil {
		return "", err
	}
	return w.get(ctx, f, folder, func(at int64, waits error) { told(f.Part.Size+at, waits) })
}

// one lets one at a time get a file: two would write over each other.
var one sync.Map // by where it is, a chan struct{} that takes one

func (w ways) get(ctx context.Context, f File, folder string, told func(int64, error)) (string, error) {
	path := f.In(folder)
	is, _ := one.LoadOrStore(path, make(chan struct{}, 1))
	turn, _ := is.(chan struct{})
	select {
	case turn <- struct{}{}:
		defer func() { <-turn }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if f.is(path) {
		told(f.Size, nil)
		return path, nil
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", err
	}
	for wait, wrong := waits, 0; ; wait = min(2*wait, waitsMost) {
		at, more, err := w.goesOn(ctx, f, path+".part", told)
		if err == nil {
			return path, os.Rename(path+".part", path)
		}
		if errors.Is(err, errWrong) {
			if wrong++; wrong == 1 { // what was kept from another time may have been damaged here
				continue
			}
		}
		if away := new(awayError); !errors.As(err, &away) {
			return "", err
		}
		if more {
			wait = waits
		}
		told(at, err)
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(wait):
		}
	}
}

// Here is whether all of a file is in a folder, and right.
func (f File) Here(folder string) bool {
	return f.is(f.In(folder)) && (f.Part == nil || f.Part.Here(folder))
}

// In is where a file is kept in a folder. It says itself which it is, whatever its name.
func (f File) In(folder string) string { return filepath.Join(folder, f.Sum[:12]+"-"+f.base()) }

// base is its name alone, without the folders that it lies in there.
func (f File) base() string { return path.Base(f.Name) }

// is is whether all of the file is at a place, and nothing else. That takes a second or
// two for a big one.
func (f File) is(path string) bool {
	on, err := os.Open(path) //nolint:gosec // in the app's own folder
	if err != nil {
		return false
	}
	defer func() { _ = on.Close() }()
	if is, err := on.Stat(); err != nil || is.Size() != f.Size {
		return false
	}
	sum := sha256.New()
	_, err = io.Copy(sum, on)
	return err == nil && hex.EncodeToString(sum.Sum(nil)) == f.Sum
}

// awayError is that it could not be had just now, which passes by itself.
type awayError struct{ error }

func (e *awayError) Unwrap() error { return e.error }

var errWrong = errors.New("what came is not the file that this app was tried with")

// goesOn gets what is missing of it, once. It is an error unless all of it is there then,
// and right. at is how much is, and more that something came.
func (w ways) goesOn(ctx context.Context, f File, path string, told func(int64, error)) (at int64, more bool, err error) {
	on, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // in the app's own folder
	if err != nil {
		return 0, false, err
	}
	defer func() { err = errors.Join(err, on.Close()) }()
	p := &part{on: on, sum: sha256.New(), told: told}
	if p.at, err = io.Copy(p.sum, io.LimitReader(on, f.Size)); err == nil {
		err = on.Truncate(p.at) // to its size, where more was there
	}
	if err != nil {
		return 0, false, err
	}
	if had := p.at; had < f.Size {
		if err := w.fits(filepath.Dir(path), f.Size-had, f.Size); err != nil {
			return had, false, err
		}
		if err := w.asks(ctx, f, p); err != nil {
			return p.at, p.at > had, err
		}
	}
	if hex.EncodeToString(p.sum.Sum(nil)) != f.Sum {
		return 0, false, errors.Join(errWrong, os.Remove(path))
	}
	told(p.at, nil)
	return p.at, true, on.Sync() // half of it could be all that is left where the power fails now
}

// asks has the rest of it come, or all where it does not come in parts.
func (w ways) asks(ctx context.Context, f File, p *part) error {
	ctx, end := context.WithCancel(ctx)
	defer end()
	alive := time.AfterFunc(quiet, end)
	defer alive.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, host+f.at(), nil)
	if err != nil {
		return err
	}
	from := fmt.Sprintf("bytes %d-", p.at)
	if p.at > 0 {
		req.Header.Set("Range", strings.Replace(from, " ", "=", 1))
	}
	resp, err := w.by.Do(req)
	if err != nil {
		return &awayError{err}
	}
	defer func() { _ = resp.Body.Close() }()
	no := fmt.Errorf("%s answers %s", req.URL.Host, resp.Status)
	switch c := resp.StatusCode; {
	case c == http.StatusPartialContent && strings.HasPrefix(resp.Header.Get("Content-Range"), from):
	case c == http.StatusOK && resp.ContentLength >= 0 && resp.ContentLength != f.Size: // the page of somebody in between, say
		return &awayError{fmt.Errorf("%s gives %d bytes, and not the file", req.URL.Host, resp.ContentLength)}
	case c == http.StatusOK:
		if err := p.anew(); err != nil {
			return err
		}
	case c/100 == 4 && c != http.StatusRequestTimeout && c != http.StatusTooManyRequests:
		return no
	default:
		return &awayError{no}
	}
	if _, err := io.Copy(p, io.LimitReader(&body{resp.Body, alive}, f.Size-p.at)); err != nil {
		return err
	}
	if p.at < f.Size {
		return &awayError{io.ErrUnexpectedEOF}
	}
	return nil
}

// body is what comes. What goes wrong with it passes by itself, unlike what goes wrong
// with the disk.
type body struct {
	io.Reader
	alive *time.Timer
}

func (b *body) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	b.alive.Reset(quiet)
	if err != nil && !errors.Is(err, io.EOF) {
		err = &awayError{err}
	}
	return n, err
}

// part is what is there of a file so far.
type part struct {
	on   *os.File
	sum  hash.Hash // of all of it
	at   int64
	told func(int64, error)
	last time.Time
}

func (p *part) Write(b []byte) (int, error) {
	n, err := p.on.Write(b)
	_, _ = p.sum.Write(b[:n])
	p.at += int64(n)
	if now := time.Now(); now.Sub(p.last) >= tells {
		p.last = now
		p.told(p.at, nil)
	}
	return n, err
}

// anew is that it is written from its start.
func (p *part) anew() error {
	p.at = 0
	p.sum.Reset()
	_, err := p.on.Seek(0, io.SeekStart)
	return err
}

// Fits is an error where there is no room for all of a file on the disk of a folder.
func Fits(folder string, f File) error {
	return ways{room: free}.fits(folder, f.Whole(), f.Whole())
}

func (w ways) fits(folder string, more, all int64) error {
	if left, err := w.room(folder); err == nil && left-more < spare {
		return fmt.Errorf("there is not enough room on the disk: it takes %.0f MB, and 2 GB have to stay free", float64(all)/1e6)
	}
	return nil
}

// ours is what this package calls a file.
var ours = regexp.MustCompile(`^[0-9a-f]{12}-.`)

// Tidy removes from a folder what is none of some files, also what is there of one in part. The
// same file may be in two repositories, and is kept here once: so it goes with the last of them.
func Tidy(folder string, keep []File) (err error) {
	all, _ := os.ReadDir(folder)
	for _, is := range all {
		name := strings.TrimSuffix(is.Name(), ".part")
		kept := func(f File) bool { // as most disks have it
			for ; ; f = *f.Part {
				if strings.EqualFold(filepath.Base(f.In(folder)), name) || f.Part == nil {
					return strings.EqualFold(filepath.Base(f.In(folder)), name)
				}
			}
		}
		if ours.MatchString(name) && !slices.ContainsFunc(keep, kept) {
			err = errors.Join(err, os.Remove(filepath.Join(folder, is.Name())))
		}
	}
	return err
}

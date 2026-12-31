package hub

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Nobody but Hugging Face is asked in earnest, and it has far more than a test should
// get. So these have a shelf in its place, with one file on it.

var (
	holds = bytes.Repeat([]byte("what a small model knows. "), 10_000)
	file  = of(holds)
)

func of(b []byte) File {
	sum := sha256.Sum256(b)
	return File{Repo: "someone/a-model", Version: "0123abcd", Name: "a model.gguf", Size: int64(len(b)), Sum: hex.EncodeToString(sum[:])}
}

type way = func(r *http.Request, from int) (*http.Response, error)

// shelf answers each time with the next of its ways, and with the last from then on.
type shelf struct {
	ways  []way
	asked []string // the ranges, in order
	at    []time.Time
}

func (s *shelf) RoundTrip(r *http.Request) (*http.Response, error) {
	if want := "https://huggingface.co/someone/a-model/resolve/0123abcd/a%20model.gguf"; r.URL.String() != want {
		return nil, fmt.Errorf("asked for %s, want %s", r.URL, want)
	}
	from := 0
	if is := r.Header.Get("Range"); is != "" {
		if _, err := fmt.Sscanf(is, "bytes=%d-", &from); err != nil {
			return nil, err
		}
	}
	s.asked, s.at = append(s.asked, r.Header.Get("Range")), append(s.at, time.Now())
	resp, err := s.ways[min(len(s.asked), len(s.ways))-1](r, from)
	if resp != nil {
		resp.Request = r
	}
	return resp, err
}

func answer(status int, body io.Reader) *http.Response {
	return &http.Response{StatusCode: status, Status: fmt.Sprint(status, " ", http.StatusText(status)), Header: http.Header{}, Body: io.NopCloser(body), ContentLength: -1}
}

// gives has it come from the byte asked for on, and break where most of it is left out.
func gives(b []byte, most int, breaks error) way {
	return func(_ *http.Request, from int) (*http.Response, error) {
		body := io.Reader(bytes.NewReader(b[from:][:min(most, len(b)-from)]))
		if breaks != nil {
			body = io.MultiReader(body, broken{breaks})
		}
		resp := answer(http.StatusOK, body)
		resp.ContentLength = int64(len(b))
		if from > 0 {
			resp = answer(http.StatusPartialContent, body)
			resp.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(b)-1, len(b)))
		}
		return resp, nil
	}
}

type broken struct{ why error }

func (b broken) Read([]byte) (int, error) { return 0, b.why }

func says(status int) way {
	return func(*http.Request, int) (*http.Response, error) { return answer(status, strings.NewReader("no")), nil }
}

var whole = gives(holds, len(holds), nil)

func plenty(string) (int64, error) { return 1e12, nil }

func (s *shelf) from() ways { return ways{&http.Client{Transport: s}, plenty} }

func nobody(int64, error) {}

// is fails where the folder has anything but the file, or the file is another.
func is(t *testing.T, path, folder string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("got %d bytes at %s (%v), want the %d there are", len(got), path, err, len(want))
	}
	if all, err := os.ReadDir(folder); err != nil || len(all) != 1 {
		t.Errorf("the folder has %v (%v), want the file alone", all, err)
	}
}

func TestAFileIsGotOnce(t *testing.T) {
	t.Parallel()
	s, folder := &shelf{ways: []way{whole}}, filepath.Join(t.TempDir(), "models")
	path, err := s.from().get(t.Context(), file, folder, nobody)
	if err != nil {
		t.Fatal(err)
	}
	is(t, path, folder, holds)
	if runtime.GOOS != "windows" {
		for at, want := range map[string]os.FileMode{folder: 0o700, path: 0o600} {
			if info, err := os.Stat(at); err != nil || info.Mode().Perm() != want {
				t.Errorf("%s is open as %v (%v), want %v: it is this person's alone", at, info.Mode().Perm(), err, want)
			}
		}
	}
	var told []int64
	again, err := s.from().get(t.Context(), file, folder, func(at int64, _ error) { told = append(told, at) })
	if err != nil || again != path || len(s.asked) != 1 || !slices.Equal(told, []int64{file.Size}) {
		t.Errorf("the second time it is %s (%v), after %d requests, and %v bytes are said to be there; want %s after the first alone", again, err, len(s.asked), told, path)
	}
}

// An app is ended at any moment, and what came so far was the most of an hour for some.
func TestItGoesOnWhereItStopped(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	ctx, end := context.WithCancel(t.Context())
	stops := func(r *http.Request, from int) (*http.Response, error) {
		resp, err := gives(holds, 70_000, nil)(r, from)
		resp.Body = io.NopCloser(io.MultiReader(resp.Body, reads(func() error { end(); return ctx.Err() })))
		return resp, err
	}
	if path, err := (&shelf{ways: []way{stops}}).from().get(ctx, file, folder, nobody); !errors.Is(err, context.Canceled) || path != "" {
		t.Fatalf("got %q, %v, want that it was ended", path, err)
	}
	if all, _ := os.ReadDir(folder); len(all) != 1 || !strings.HasSuffix(all[0].Name(), ".part") {
		t.Fatalf("the folder has %v, want a part that is called one", all)
	}
	s := &shelf{ways: []way{whole}}
	path, err := s.from().get(t.Context(), file, folder, nobody)
	if err != nil {
		t.Fatal(err)
	}
	is(t, path, folder, holds)
	if want := []string{"bytes=70000-"}; !slices.Equal(s.asked, want) {
		t.Errorf("asked for %q, want %q", s.asked, want)
	}
}

type reads func() error

func (r reads) Read([]byte) (int, error) { return 0, r() }

// What passes by itself is waited for, longer each time, and no more once something
// comes. They are told why.
func TestWhatPassesIsTriedAgain(t *testing.T) {
	t.Parallel()
	gone := errors.New("no such host")
	none := func(*http.Request, int) (*http.Response, error) { return nil, gone }
	never := func(r *http.Request, _ int) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	}
	stalls := func(r *http.Request, from int) (*http.Response, error) {
		resp, err := gives(holds, 5000, nil)(r, from)
		resp.Body = io.NopCloser(io.MultiReader(resp.Body, reads(func() error { <-r.Context().Done(); return r.Context().Err() })))
		return resp, err
	}
	slow := func(r *http.Request, _ int) (*http.Response, error) {
		left := bytes.NewReader(holds)
		return answer(http.StatusOK, reader(func(p []byte) (int, error) {
			if time.Sleep(quiet - time.Second); r.Context().Err() != nil {
				return 0, r.Context().Err()
			}
			return left.Read(p[:20_000])
		})), nil
	}
	hotel := func(*http.Request, int) (*http.Response, error) { // whose network wants a room number first
		page := "<html>Welcome! Please sign in."
		resp := answer(http.StatusOK, strings.NewReader(page))
		resp.ContentLength = int64(len(page))
		return resp, nil
	}
	another := func(r *http.Request, _ int) (*http.Response, error) {
		resp, err := gives(holds, 9000, nil)(r, 9)
		return resp, err
	}
	for name, c := range map[string]struct {
		ways  []way
		asked []string
		after []time.Duration // the one before
	}{
		"no network": {
			ways:  []way{none, none, none, whole},
			asked: []string{"", "", "", ""}, after: []time.Duration{0, time.Second, 2 * time.Second, 4 * time.Second},
		},
		"busy": {
			ways:  []way{says(503), says(429), says(408), says(500), whole},
			asked: []string{"", "", "", "", ""}, after: []time.Duration{0, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second},
		},
		"it breaks": {
			ways:  []way{says(503), says(503), gives(holds, 1000, gone), gives(holds, 1000, gone), whole},
			asked: []string{"", "", "", "bytes=1000-", "bytes=2000-"}, after: []time.Duration{0, time.Second, 2 * time.Second, time.Second, time.Second},
		},
		"it ends early": {
			ways:  []way{gives(holds, 1000, nil), whole},
			asked: []string{"", "bytes=1000-"}, after: []time.Duration{0, time.Second},
		},
		"nobody answers": {
			ways:  []way{never, whole},
			asked: []string{"", ""}, after: []time.Duration{0, quiet + time.Second},
		},
		"nothing more comes": {
			ways:  []way{stalls, whole},
			asked: []string{"", "bytes=5000-"}, after: []time.Duration{0, quiet + time.Second},
		},
		"it comes slowly": {ways: []way{slow}, asked: []string{""}, after: []time.Duration{0}},
		"all of it each time": {
			ways:  []way{gives(holds, 1000, gone), func(r *http.Request, _ int) (*http.Response, error) { return whole(r, 0) }},
			asked: []string{"", "bytes=1000-"}, after: []time.Duration{0, time.Second},
		},
		"a page of somebody in between": {
			ways:  []way{gives(holds, 1000, gone), hotel, hotel, whole},
			asked: []string{"", "bytes=1000-", "bytes=1000-", "bytes=1000-"}, after: []time.Duration{0, time.Second, 2 * time.Second, 4 * time.Second},
		},
		"another part": {
			ways:  []way{gives(holds, 1000, gone), another, whole},
			asked: []string{"", "bytes=1000-", "bytes=1000-"}, after: []time.Duration{0, time.Second, 2 * time.Second},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				s, folder, why := &shelf{ways: c.ways}, t.TempDir(), 0
				path, err := s.from().get(t.Context(), file, folder, func(_ int64, waits error) {
					if waits != nil {
						why++
					}
				})
				if err != nil {
					t.Fatal(err)
				}
				is(t, path, folder, holds)
				var after []time.Duration
				for i, at := range s.at {
					after = append(after, at.Sub(s.at[max(0, i-1)]))
				}
				if !slices.Equal(s.asked, c.asked) || !slices.Equal(after, c.after) {
					t.Errorf("asked for %q after %v, want %q after %v", s.asked, after, c.asked, c.after)
				}
				if why != len(c.ways)-1 {
					t.Errorf("they were told %d times why it waits, want %d", why, len(c.ways)-1)
				}
			})
		})
	}
}

// Away for days, it is asked for once a minute, and it is over the moment the app is.
func TestItWaitsForDays(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := &shelf{ways: []way{says(502)}}
		ctx, end := context.WithTimeout(t.Context(), 48*time.Hour)
		defer end()
		began := time.Now()
		_, err := s.from().get(ctx, file, t.TempDir(), nobody)
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(began) != 48*time.Hour {
			t.Errorf("%v after %s, want that it was ended, at once", err, time.Since(began))
		}
		if n := len(s.asked); n < 48*60 || n > 48*60+10 {
			t.Errorf("asked %d times in two days, want once a minute", n)
		}
	})
}

// What does not pass by itself is said, and nobody is asked again.
func TestWhatDoesNotPassIsSaid(t *testing.T) {
	t.Parallel()
	for _, status := range []int{400, 401, 403, 404, 410, 416, 451} {
		s := &shelf{ways: []way{says(status)}}
		_, err := s.from().get(t.Context(), file, t.TempDir(), nobody)
		if want := fmt.Sprintf("huggingface.co answers %d %s", status, http.StatusText(status)); err == nil || err.Error() != want || len(s.asked) != 1 {
			t.Errorf("%d is told as %v after %d requests, want %q after one", status, err, len(s.asked), want)
		}
	}
	s, in := &shelf{ways: []way{whole}}, filepath.Join(t.TempDir(), "taken")
	if err := os.WriteFile(in, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.from().get(t.Context(), file, in, nobody); err == nil || len(s.asked) != 0 {
		t.Errorf("a folder that is none is told as %v after %d requests, want an error and nobody asked", err, len(s.asked))
	}
	folder := t.TempDir()
	if err := os.Mkdir(filepath.Join(folder, file.Sum[:12]+"-"+file.Name+".part"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.from().get(t.Context(), file, folder, nobody); err == nil || len(s.asked) != 0 {
		t.Errorf("a file that cannot be written is told as %v after %d requests, want an error and nobody asked", err, len(s.asked))
	}
}

// An engine opens whatever has the file's name. So nothing else may ever have it.
func TestAnotherFileIsNeverThere(t *testing.T) {
	t.Parallel()
	bad := bytes.Repeat([]byte("something else altogether "), 10_000)
	folder := t.TempDir()
	s := &shelf{ways: []way{gives(bad, len(bad), nil)}}
	path, err := s.from().get(t.Context(), file, folder, nobody)
	if !errors.Is(err, errWrong) || path != "" || len(s.asked) != 2 {
		t.Errorf("got %q, %v after %d requests, want that it is another file, after two", path, err, len(s.asked))
	}
	if all, _ := os.ReadDir(folder); len(all) != 0 {
		t.Errorf("the folder has %v, want nothing", all)
	}

	// Half a file is what a computer may be left with where its power failed.
	for name, was := range map[string][]byte{
		"a part that was damaged":    append(bytes.Repeat([]byte{0}, 4000), holds[4000:9000]...),
		"all of it, but damaged":     bytes.Repeat([]byte{0}, len(holds)),
		"longer than all of it":      append(slices.Clone(holds), "more"...),
		"all of it, but its name":    holds,
		"another version of ours":    bad,
		"nothing, but it was opened": nil,
	} {
		folder := t.TempDir()
		if err := os.WriteFile(filepath.Join(folder, file.Sum[:12]+"-"+file.Name+".part"), was, 0o600); err != nil {
			t.Fatal(err)
		}
		s := &shelf{ways: []way{whole}}
		path, err := s.from().get(t.Context(), file, folder, nobody)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		is(t, path, folder, holds)
	}
	// What has the name may be none of it: a disk loses some, or somebody wrote to it.
	for _, was := range [][]byte{holds[:100], append(slices.Clone(holds[:len(holds)-1]), 0)} {
		folder = t.TempDir()
		if err := os.WriteFile(filepath.Join(folder, file.Sum[:12]+"-"+file.Name), was, 0o600); err != nil {
			t.Fatal(err)
		}
		if path, err = (&shelf{ways: []way{whole}}).from().get(t.Context(), file, folder, nobody); err != nil {
			t.Fatal(err)
		}
		is(t, path, folder, holds)
	}
}

func TestADiskIsNotFilledUp(t *testing.T) {
	t.Parallel()
	big := file
	big.Size = 812e6
	for _, c := range []struct {
		free int64
		had  int
		ok   bool
	}{{2_811e6, 0, false}, {2_813e6, 0, true}, {2_812e6 - 50_000, 100_000, true}, {2_812e6 - 150_000, 100_000, false}} {
		folder, stop := t.TempDir(), errors.New("asked")
		if err := os.WriteFile(filepath.Join(folder, big.Sum[:12]+"-"+big.Name+".part"), holds[:c.had], 0o600); err != nil {
			t.Fatal(err)
		}
		ctx, end := context.WithCancel(t.Context())
		s := &shelf{ways: []way{func(*http.Request, int) (*http.Response, error) { end(); return nil, stop }}}
		w := s.from()
		w.room = func(in string) (int64, error) {
			if in != folder {
				t.Errorf("looked at the disk of %s, want that of %s", in, folder)
			}
			return c.free, nil
		}
		_, err := w.get(ctx, big, folder, nobody)
		end()
		if c.ok != (len(s.asked) == 1) {
			t.Errorf("with %d bytes free and %d there: %v after %d requests, want it got: %v", c.free, c.had, err, len(s.asked), c.ok)
		}
		if want := "there is not enough room on the disk: it takes 812 MB, and 2 GB have to stay free"; !c.ok && (err == nil || err.Error() != want) {
			t.Errorf("it is told as %v, want %q", err, want)
		}
	}
	if left, err := free(t.TempDir()); err != nil || left <= 0 {
		t.Errorf("this disk has %d bytes free (%v)", left, err)
	}
}

// What is on no list goes, as another version that an older app of ours had. What they got
// themselves stays, also where not all of it is there yet, and so does what is not ours.
func TestWhatIsOnNoListGoes(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	comes := of([]byte("another"))
	comes.Name = "in/another.gguf"
	names := []string{file.Sum[:12] + "-a model.gguf", "0123456789ab-a model.gguf", "ba9876543210-a model.gguf.part", comes.Sum[:12] + "-another.gguf.part", "another.gguf", "choices.json", "0123456789ab"}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(folder, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	left := func() (all []string) {
		is, _ := os.ReadDir(folder)
		for _, e := range is {
			all = append(all, e.Name())
		}
		return all
	}
	same := file // in the repository of somebody else, who calls it a little differently
	same.Repo, same.Name = "somebody/else", strings.ToUpper(file.Name)
	for _, keep := range [][]File{{file, comes}, {same, comes}} {
		want := []string{"0123456789ab", names[0], names[3], "another.gguf", "choices.json"}
		if err := Tidy(folder, keep); err != nil {
			t.Error(err)
		}
		if slices.Sort(want); !slices.Equal(left(), want) {
			t.Errorf("with %q the folder has %q, want %q", keep[0].Repo, left(), want)
		}
	}
	for range 2 { // also where they are gone already
		if err := Tidy(folder, nil); err != nil {
			t.Error(err)
		}
	}
	if want := []string{"0123456789ab", "another.gguf", "choices.json"}; !slices.Equal(left(), want) {
		t.Errorf("without them it has %q, want %q", left(), want)
	}
	stays := filepath.Join(folder, names[0])
	if err := errors.Join(os.Mkdir(stays, 0o700), os.WriteFile(filepath.Join(stays, "x"), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	if err := Tidy(folder, nil); err == nil {
		t.Error("nobody is told that one takes its room still")
	}
}

func TestTheyAreToldHowMuchIsThere(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		left := bytes.NewReader(holds)
		slow := func(*http.Request, int) (*http.Response, error) { // a thousand bytes in 10 ms
			return answer(http.StatusOK, reader(func(p []byte) (int, error) { time.Sleep(10 * time.Millisecond); return left.Read(p[:1000]) })), nil
		}
		var got []int64
		if _, err := (&shelf{ways: []way{slow}}).from().get(t.Context(), file, t.TempDir(), func(at int64, waits error) {
			if waits != nil {
				t.Error(waits)
			}
			got = append(got, at)
		}); err != nil {
			t.Fatal(err)
		}
		if !slices.IsSorted(got) || got[len(got)-1] != file.Size || len(got) < 10 || len(got) > 13 {
			t.Errorf("told of %v within 2.6 s, want one every quarter of a second, and all of it in the end", got)
		}
	})
}

type reader func([]byte) (int, error)

func (r reader) Read(p []byte) (int, error) { return r(p) }

// Two who want the same file have it one after the other, and it comes once.
func TestOneFileComesOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		slow := func(r *http.Request, from int) (*http.Response, error) {
			time.Sleep(time.Second)
			return whole(r, from)
		}
		s, folder := &shelf{ways: []way{slow}}, t.TempDir()
		w := s.from()
		got := make(chan error, 2)
		for range 2 {
			go func() {
				_, err := w.get(t.Context(), file, folder, nobody)
				got <- err
			}()
		}
		if err := errors.Join(<-got, <-got); err != nil {
			t.Error(err)
		}
		if len(s.asked) != 1 {
			t.Errorf("it was asked for %d times", len(s.asked))
		}
		over, end := context.WithCancel(t.Context())
		end()
		is, _ := one.LoadOrStore(file.In(folder), make(chan struct{}, 1))
		is.(chan struct{}) <- struct{}{} //nolint:forcetypeassert,errcheck // it is one
		if _, err := w.get(over, file, folder, nobody); !errors.Is(err, context.Canceled) {
			t.Errorf("whoever wants it no more waits: %v", err)
		}
	})
}

// One that has a part comes with it, and how much is here is told of both. It is here only with
// its part, and both are kept.
func TestAPartComesWithIt(t *testing.T) {
	t.Parallel()
	folder, sum := t.TempDir(), "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" // of abc
	f := File{Repo: "a/b", Name: "m.gguf", Sum: sum, Size: 3, Part: &File{Repo: "a/b", Name: "part.gguf", Sum: sum, Size: 3}}
	if f.Whole() != 6 {
		t.Errorf("it is %d bytes", f.Whole())
	}
	if err := os.WriteFile(f.In(folder), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	if f.Seems(folder) || f.Here(folder) {
		t.Error("it is here without its part")
	}
	if err := os.WriteFile(f.Part.In(folder), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !f.Seems(folder) || !f.Here(folder) {
		t.Error("it is not here with its part")
	}
	var told []int64
	if at, err := Get(t.Context(), f, folder, func(at int64, _ error) { told = append(told, at) }); err != nil || at != f.In(folder) {
		t.Errorf("it is at %q, %v", at, err)
	}
	if !slices.Equal(told, []int64{3, 6}) {
		t.Errorf("they are told of %d bytes", told)
	}
	if err := Tidy(folder, []File{f}); err != nil || !f.Here(folder) {
		t.Errorf("one of them was removed, %v", err)
	}
	if err := Tidy(folder, nil); err != nil || f.Seems(folder) || f.Part.Seems(folder) {
		t.Errorf("one of them stays, %v", err)
	}
}

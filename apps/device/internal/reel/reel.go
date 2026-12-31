// Package reel keeps the last while of what was on the screen, on this computer alone: a picture
// where something changed, with when that was, in which app, and what it said. The oldest one goes
// as a new one comes.
//
// It is an hour of all that somebody does. So each picture is locked with a key that is in memory
// alone: once this app ends, nobody can read them any more, and the next one takes them away.
package reel

import (
	"cmp"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// Shot is one picture of the reel, by its number, without the picture itself.
type Shot struct {
	ID    int
	At    time.Time
	Until time.Time // when it was last seen like this
	App   string
	Title string
	// Window is which one of its app's it is, as its system knows it.
	Window uint64
	// Says are the words in the window, as far as it has names.
	Says string
	// Texts are the first of these, one by one, where an agent is told what came and went (Watch.Tells).
	Texts []string

	bytes int64
}

const (
	// most is how many there are at most: one a second, for an hour. Those that came faster go first, but
	// none that is fresh, as what just happened is asked about most.
	most  = 3600
	fresh = 2 * time.Minute
	// bytesMost is how much of the disk they take at most.
	bytesMost = 1 << 30
	ending    = ".shot"
)

// ErrGone is a picture that is not there any more.
var ErrGone = errors.New("that picture is gone")

// Reel is the last while. Several goroutines may use it.
type Reel struct {
	folder string
	lock   cipher.AEAD
	now    func() time.Time

	mu    sync.Mutex
	keeps time.Duration // how far back it goes, or nothing is kept
	next  int
	shots []Shot // the oldest first
	bytes int64
	epoch uint64 // goes up where what is being read may not be kept any more
}

// New is an empty reel in a folder of its own. What another one left there is taken away.
func New(folder string) (*Reel, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	lock, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	r := &Reel{folder: folder, lock: lock, now: time.Now}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return nil, fmt.Errorf("a place for the last hour: %w", err)
	}
	left, err := filepath.Glob(filepath.Join(folder, "*"+ending))
	for _, path := range left {
		err = errors.Join(err, os.Remove(path))
	}
	return r, err
}

func (r *Reel) path(id int) string { return filepath.Join(r.folder, strconv.Itoa(id)+ending) }

// bound is what a picture is locked together with: its number, so that none passes for another.
func bound(id int) []byte { return binary.BigEndian.AppendUint64(nil, uint64(id)) } //nolint:gosec // it only grows

// Keeps is how far back it goes from now on. With nothing, all of it is gone.
func (r *Reel) Keeps(back time.Duration) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.keeps = back
	if back <= 0 {
		r.epoch++
	}
	return r.flush()
}

// On is whether anything is kept.
func (r *Reel) On() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.keeps > 0
}

// Add keeps one more, as a JPEG.
func (r *Reel) Add(s Shot, picture []byte) error {
	_, err := r.add(s, picture, r.since())
	return err
}

// since is taken before a window is read, for add. What is too old goes, also while nothing new comes.
func (r *Reel) since() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	_ = r.flush()
	return r.epoch
}

// Stale has what is being read right now not kept.
func (r *Reel) Stale() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.epoch++
}

// still is that a shot, the newest one, is how things look now. It is not where that one is gone.
func (r *Reel) still(id int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_ = r.flush()
	n := len(r.shots)
	if n == 0 || r.shots[n-1].ID != id {
		return false
	}
	r.shots[n-1].Until = r.now()
	return true
}

// add is Add for what was read since an epoch: it gives its number, or 0 where it is not kept.
func (r *Reel) add(s Shot, picture []byte, epoch uint64) (int, error) {
	nonce := make([]byte, r.lock.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return 0, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.keeps <= 0 || r.epoch != epoch {
		return 0, nil
	}
	r.next++
	s.ID, s.At = r.next, cmp.Or(s.At, r.now())
	s.Until = s.At
	locked := r.lock.Seal(nonce, nonce, picture, bound(s.ID))
	if err := os.WriteFile(r.path(s.ID), locked, 0o600); err != nil {
		_ = os.Remove(r.path(s.ID)) // half of it
		return 0, fmt.Errorf("keeping what was on the screen: %w", err)
	}
	s.bytes = int64(len(locked))
	r.bytes += s.bytes
	r.shots = append(r.shots, s)
	return s.ID, r.flush()
}

// flush takes away what is too old or too much. The lock is held.
func (r *Reel) flush() (err error) {
	since := r.now().Add(-r.keeps)
	for len(r.shots) > 0 {
		i := 0
		if r.keeps > 0 && !r.shots[0].Until.Before(since) {
			if len(r.shots) <= most && r.bytes <= bytesMost {
				return err
			}
			i = r.spare()
		}
		err = errors.Join(err, r.drop(i))
	}
	return err
}

// spare is which one goes where there are too many: the oldest that another followed within a second, so that
// to look often does not shorten how far back it goes, or else the oldest. The lock is held.
func (r *Reel) spare() int {
	old := r.now().Add(-fresh)
	for i := range len(r.shots) - 1 {
		next := r.shots[i+1].At
		if next.After(old) {
			break
		}
		if next.Sub(r.shots[i].At) < each {
			return i
		}
	}
	return 0
}

// drop takes one away. The lock is held.
func (r *Reel) drop(i int) error {
	s := r.shots[i]
	if r.bytes -= s.bytes; i == 0 {
		r.shots = r.shots[1:]
	} else {
		r.shots = slices.Delete(r.shots, i, i+1)
	}
	if err := os.Remove(r.path(s.ID)); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Forget takes all of it away. It goes on from there.
func (r *Reel) Forget() (err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.epoch++
	for len(r.shots) > 0 {
		err = errors.Join(err, r.drop(0))
	}
	return err
}

// Has is how many there are, and how many bytes they take.
func (r *Reel) Has() (n int, bytes int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	_ = r.flush()
	return len(r.shots), r.bytes
}

// Picture is one of them, as a JPEG.
func (r *Reel) Picture(id int) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	_ = r.flush()
	if !slices.ContainsFunc(r.shots, func(s Shot) bool { return s.ID == id }) {
		return nil, ErrGone
	}
	locked, err := os.ReadFile(r.path(id))
	if err != nil || len(locked) < r.lock.NonceSize() {
		return nil, ErrGone
	}
	n := r.lock.NonceSize()
	picture, err := r.lock.Open(nil, locked[:n], locked[n:], bound(id))
	if err != nil {
		return nil, ErrGone // somebody else wrote it
	}
	return picture, nil
}

// from is how far a time is from when a shot was on the screen.
func (s Shot) from(at time.Time) time.Duration {
	return max(s.At.Sub(at), at.Sub(s.Until), 0)
}

// Around are up to n shots that fit something somebody said: those with its words first, and then
// those closest to a time, or the newest where that is none. No model can look at all of an hour.
func (r *Reel) Around(said string, at time.Time, n int) []Shot {
	r.mu.Lock()
	_ = r.flush()
	all := slices.Clone(r.shots)
	r.mu.Unlock()
	want := words.Telling(said) // which may be none, where all of it is when that was
	at = cmp.Or(at, r.now())
	fit := map[int]int{}
	for _, s := range all {
		have := words.Stems(s.App + " " + s.Title + " " + s.Says)
		for _, w := range want {
			if have[w] {
				fit[s.ID]++
			}
		}
	}
	slices.SortStableFunc(all, func(a, b Shot) int {
		return cmp.Or(fit[b.ID]-fit[a.ID], cmp.Compare(a.from(at), b.from(at)))
	})
	var out []Shot
	for _, s := range all { // one of each window: the next second of it tells nothing more
		if len(out) == n {
			break
		}
		if !slices.ContainsFunc(out, func(o Shot) bool { return o.App == s.App && o.Title == s.Title }) {
			out = append(out, s)
		}
	}
	return out
}

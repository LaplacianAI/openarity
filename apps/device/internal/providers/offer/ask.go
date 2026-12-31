package offer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

// Kind is what went wrong. There are six, and what else there may be is Away.
type Kind uint8

const (
	Away    Kind = iota // it cannot be reached, or does not answer as it should
	Key                 // it does not take the key
	Credit              // there is none left
	Busy                // too many ask at once
	Long                // it was given too much
	Refused             // it does not know that model, or the model does something else
)

// Error is what went wrong with a provider. What that one wrote of it is in no error: it
// may say back the key, or what they said.
type Error struct {
	Who  string
	Kind Kind
	why  error // of ours, as that nobody waits any more
}

func (e *Error) Error() string {
	switch e.Kind {
	case Key:
		return e.Who + " does not take this key"
	case Credit:
		return "there is no credit left at " + e.Who
	case Busy:
		return e.Who + " has too much to do just now"
	case Long:
		return "that was too long for " + e.Who
	case Refused:
		return e.Who + " cannot do this with that model"
	case Away:
	}
	return e.Who + " does not answer"
}

func (e *Error) Unwrap() error { return e.why }

// usual asks a provider. It follows no redirect: what it sends is for whoever they chose.
var usual = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

const answerMost = 16 << 20 // bytes: a sentence as sound, written as text, takes one or two

// sends sends a request to who, and gives an answer that is one. Whoever calls it closes that.
func (a Access) sends(who string, req *http.Request) (*http.Response, error) {
	by := a.By
	if by == nil {
		by = usual
	}
	resp, err := by.Do(req) //nolint:gosec // to whom they chose, or where they said that their gateway is (Address)
	if err != nil {
		return nil, &Error{Who: who, why: gaveUp(req.Context())}
	}
	if resp.StatusCode/100 != 2 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, answerMost))
		_ = resp.Body.Close()
		return nil, &Error{Who: who, Kind: kindOf(resp.StatusCode, body)}
	}
	return resp, nil
}

// Ask sends a request to who, and reads its answer into out.
func (a Access) Ask(who string, req *http.Request, out any) error {
	resp, err := a.sends(who, req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, answerMost))
	if err != nil {
		return &Error{Who: who, why: gaveUp(req.Context())}
	}
	if json.Unmarshal(body, out) != nil {
		return &Error{Who: who}
	}
	return nil
}

// Sound sends a request to who, and gives the sound that comes back while it comes
// (speech.Voice). It is a file (WAV), or, where rate says how many samples a second it has,
// the sound alone.
func (a Access) Sound(who string, req *http.Request, rate int) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		resp, err := a.sends(who, req)
		if err != nil {
			yield(nil, err)
			return
		}
		defer func() { _ = resp.Body.Close() }()
		away := func(error) error { return &Error{Who: who, why: gaveUp(req.Context())} }
		sound, kind := io.Reader(resp.Body), resp.Header.Get("Content-Type")
		if rate == 0 {
			sound, rate, err = speech.Unwrap(resp.Body)
		} else if strings.Contains(kind, "json") || strings.Contains(kind, "text/") { // it says something instead
			err = speech.ErrNoSound
		}
		if err != nil {
			yield(nil, away(err))
			return
		}
		some := false
		for piece, err := range speech.Pieces(sound, rate, away) {
			some = true
			if !yield(piece, err) {
				return
			}
		}
		if !some {
			yield(nil, away(nil))
		}
	}
}

// JSON is a request to an address with what stands in body.
func JSON(ctx context.Context, address string, body any) (*http.Request, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return req, nil
}

// Fails is a sound that is none, and why.
func Fails(err error) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) { yield(nil, err) }
}

// gaveUp is that nobody waits any more, if so.
func gaveUp(ctx context.Context) error { return ctx.Err() }

// noCredit is how some say with another status that they want money first.
var noCredit = []string{"insufficient_quota", "insufficient_credit", "insufficient_funds", "quota_exceeded", "payment_required", "billing"}

// kindOf is what an answer that is no answer means.
func kindOf(status int, body []byte) Kind {
	says := strings.ToLower(string(body))
	switch {
	case status == http.StatusPaymentRequired:
		return Credit
	case status/100 == 4 && status != http.StatusNotFound:
		for _, word := range noCredit {
			if strings.Contains(says, word) {
				return Credit
			}
		}
	}
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return Key
	case http.StatusTooManyRequests, 529: // which some give for that
		return Busy
	case http.StatusRequestEntityTooLarge:
		return Long
	case http.StatusBadRequest, http.StatusNotFound, http.StatusUnprocessableEntity:
		return Refused
	}
	return Away
}

// refused is whether one did not take what it was asked.
func refused(err error) bool {
	is := new(Error)
	return errors.As(err, &is) && is.Kind == Refused
}

// ErrAddress is that somebody's gateway cannot be there.
var ErrAddress = errors.New("this is no address of a gateway")

// Address is where a gateway is, as a person writes it, up to its paths. What they say and
// what is in front of them goes there: so it is over https, or on this computer.
func Address(written string) (string, error) {
	if written = strings.TrimSpace(written); written != "" && !strings.Contains(written, "://") {
		written = "https://" + written
	}
	written = strings.TrimRight(written, "/")
	u, err := url.Parse(written)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", ErrAddress
	}
	ip := net.ParseIP(u.Hostname())
	here := u.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
	if u.Scheme != "https" && (u.Scheme != "http" || !here) {
		return "", fmt.Errorf("%s has to be https: your key goes to it, and what you say", u.Hostname())
	}
	return strings.TrimSuffix(written, "/v1"), nil
}

// Host is whom a gateway's address leads to, or nothing where it is none.
func Host(written string) string {
	address, err := Address(written)
	if err != nil {
		return ""
	}
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Host)
}

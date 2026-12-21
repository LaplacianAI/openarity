package cli

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"
)

const (
	maxBodyInAnError = 200
	noSuchRoute      = "404 page not found"
)

// ErrForbidden is a 403. It is a value rather than a sentence so a command
// that knows which permission its route needs can say so: the brain answers
// a refusal without naming it, and "not allowed" alone sends somebody to
// guess.
var ErrForbidden = errors.New("you are not allowed to do that")

// Needs names the permission a refused command required. Permissions are
// granted to roles per team, so the sentence says where to ask as well.
func Needs(err error, permission string) error {
	if errors.Is(err, ErrForbidden) {
		return fmt.Errorf("%w — it needs %s in that team, which a team admin can grant", err, permission)
	}
	return err
}

type (
	okResponse[T any] interface {
		GetJSON200() *T
		GetBody() []byte
		StatusCode() int
	}
	createdResponse[T any] interface {
		GetJSON201() *T
		GetBody() []byte
		StatusCode() int
	}
	acceptedResponse[T any] interface {
		GetJSON202() *T
		GetBody() []byte
		StatusCode() int
	}
	startedResponse[T any] interface {
		GetJSON200() *T
		GetJSON202() *T
		GetBody() []byte
		StatusCode() int
	}
	emptyResponse interface {
		GetBody() []byte
		StatusCode() int
	}
)

func Result[T any](res okResponse[T], err error) (*T, error) {
	if err != nil {
		return nil, err
	}
	if body := res.GetJSON200(); body != nil {
		return body, nil
	}
	return nil, APIError(res.StatusCode(), res.GetBody())
}

func Created[T any](res createdResponse[T], err error) (*T, error) {
	if err != nil {
		return nil, err
	}
	if body := res.GetJSON201(); body != nil {
		return body, nil
	}
	return nil, APIError(res.StatusCode(), res.GetBody())
}

func Accepted[T any](res acceptedResponse[T], err error) (*T, error) {
	if err != nil {
		return nil, err
	}
	if body := res.GetJSON202(); body != nil {
		return body, nil
	}
	return nil, APIError(res.StatusCode(), res.GetBody())
}

// Started unwraps a start that either queued a new run (202) or handed its
// input to the run already working in the session (200); steered says which.
func Started[T any](res startedResponse[T], err error) (body *T, steered bool, _ error) {
	if err != nil {
		return nil, false, err
	}
	if body := res.GetJSON202(); body != nil {
		return body, false, nil
	}
	if body := res.GetJSON200(); body != nil {
		return body, true, nil
	}
	return nil, false, APIError(res.StatusCode(), res.GetBody())
}

func NoContent(res emptyResponse, err error) error {
	if err != nil {
		return err
	}
	if res.StatusCode() == http.StatusNoContent {
		return nil
	}
	return APIError(res.StatusCode(), res.GetBody())
}

func APIError(status int, body []byte) error {
	detail := ErrorBody(body)

	switch status {
	case http.StatusUnauthorized:
		return errors.New("not authenticated — run `oa login`")
	case http.StatusForbidden:
		return ErrForbidden
	case http.StatusNotFound:
		if detail == noSuchRoute {
			return errors.New("this brain has no such endpoint — it is probably " +
				"running an older build than `oa`")
		}
		if detail != "" && detail != "not found" {
			return errors.New(detail)
		}
		return errors.New("not found, or not visible to you")
	}

	if status >= http.StatusInternalServerError {
		if detail != "" {
			return fmt.Errorf("the brain answered %d %s: %s",
				status, http.StatusText(status), detail)
		}
		return fmt.Errorf("the brain answered %d %s", status, http.StatusText(status))
	}
	if detail != "" {
		return errors.New(detail)
	}

	return fmt.Errorf("the brain answered %d %s", status, http.StatusText(status))
}

// ErrorBody is a server's body as an error shows it: one line, its first
// maxBodyInAnError characters (counted before quoting, which may write a
// control character as several), then quoted (Safe) when it holds anything
// a terminal would act on. It is cut where a character starts, by index, so
// bytes that are not UTF-8 stay as they came and Safe quotes them.
func ErrorBody(body []byte) string {
	text := strings.Join(strings.Fields(string(body)), " ")
	if cut := cutAt(text, maxBodyInAnError); cut < len(text) {
		text = text[:cut] + "…"
	}
	return Safe(text)
}

// OneLine is s on one line, limit characters at most, the last of them an
// ellipsis when it is cut: a cell of a table.
func OneLine(s string, limit int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return s[:cutAt(s, limit-1)] + "…"
}

// cutAt is the index of s's n-th character, len(s) when it has fewer: each
// invalid byte counts as one.
func cutAt(s string, n int) int {
	i := 0
	for range n {
		if i >= len(s) {
			return len(s)
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	return i
}

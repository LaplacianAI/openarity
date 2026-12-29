package offer

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"strings"
	"unicode/utf8"
)

// Field is one of a form.
type Field struct{ Name, Is string }

// Form is a request to an address with some sound as a file, and fields beside it.
func Form(ctx context.Context, address, file string, sound []byte, fields []Field) (*http.Request, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	to, err := form.CreateFormFile("file", file)
	if err != nil {
		return nil, err
	}
	_, _ = to.Write(sound)
	for _, f := range fields {
		if err := form.WriteField(f.Name, f.Is); err != nil {
			return nil, err
		}
	}
	if err := form.Close(); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, &body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	return req, nil
}

// Names are those of names that a provider takes: so many at most, of so many letters each,
// and none with a sign that it refuses, or with a line break.
func Names(names []string, most, letters int, refuses string) []string {
	var out []string
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n == "" || utf8.RuneCountInString(n) > letters || strings.ContainsAny(n, refuses+"\r\n") {
			continue
		}
		if out = append(out, n); len(out) == most {
			break
		}
	}
	return out
}

// Sure is how likely each word has to be, where one says that.
const Sure = .5

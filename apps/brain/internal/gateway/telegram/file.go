package telegram

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"
	"unicode"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

// RepliesWithFiles: a file a run sends is a document in the chat, and a
// chart's picture a photo.
func (provider) RepliesWithFiles() {}

// ShowsPictures: a chart's picture is shown in the chat, sent with sendPhoto.
func (provider) ShowsPictures() {}

// MaxFile is the most the Bot API takes from a bot: "up to 50 MB", taken as
// decimal, which is safe either way.
func (provider) MaxFile() int64 { return 50_000_000 }

// document is a file as sendDocument, or a chart's picture as sendPhoto,
// multipart as the Bot API takes an
// upload, its bytes streamed between the fields before it and the closing
// boundary after. A file is a document, never a photo: sendPhoto recompresses,
// and a person who asked for the file wants its bytes. A chart's picture is
// the one photo, sendPhoto, as it is there to be seen in the chat, not
// kept; its 1200 pixels wide and 10 MB at most are well within what a photo
// takes. The boundary is a hash
// of the reply's id keyed by the bot's token: the same reply builds the same body
// on every attempt, and nobody without the token, as whoever wrote the file,
// can know it, so no file can hold it to end its part and add a field.
func document(token string, chatID, thread int64, out gateway.Outbound) ([]gateway.OutboundRequest, error) {
	f := out.File
	if f == nil || f.Size <= 0 {
		return nil, errors.New("telegram: a file reply with no file")
	}
	var head bytes.Buffer
	w := multipart.NewWriter(&head)
	h := hmac.New(sha256.New, []byte(token))
	h.Write([]byte(out.ID))
	if err := w.SetBoundary(hex.EncodeToString(h.Sum(nil)[:16])); err != nil {
		return nil, fmt.Errorf("telegram: the file's boundary: %w", err)
	}
	fields := [][2]string{{"chat_id", strconv.FormatInt(chatID, 10)}}
	if thread != 0 {
		fields = append(fields, [2]string{"message_thread_id", strconv.FormatInt(thread, 10)})
	}
	if f.Caption != "" {
		fields = append(fields, [2]string{"caption", f.Caption})
	}
	for _, kv := range fields {
		if err := w.WriteField(kv[0], kv[1]); err != nil {
			return nil, fmt.Errorf("telegram: the file's %s: %w", kv[0], err)
		}
	}
	ph := textproto.MIMEHeader{}
	method, field := "sendDocument", "document"
	if f.Picture {
		method, field = "sendPhoto", "photo"
	}
	ph.Set("Content-Disposition", `form-data; name="`+field+`"; filename="`+quoteSafe(f.Name)+`"`)
	ph.Set("Content-Type", f.MediaType)
	if _, err := w.CreatePart(ph); err != nil {
		return nil, fmt.Errorf("telegram: the file's part: %w", err)
	}
	// What Close writes after the part: the closing boundary alone.
	at := head.Len()
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("telegram: closing the file's body: %w", err)
	}
	tail := bytes.Clone(head.Bytes()[at:])
	header := http.Header{}
	header.Set("Content-Type", w.FormDataContentType())
	return []gateway.OutboundRequest{{
		URL: apiBase + token + "/" + method, Header: header, Body: head.Bytes()[:at],
		Stream: &gateway.Stream{Size: f.Size, Tail: tail},
	}}, nil
}

// quoteSafe is a name a quoted Content-Disposition filename can carry,
// escaped as mime/multipart escapes one: a quote or a backslash escaped, and
// no control character, as a line break would end the header.
func quoteSafe(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(name)
}

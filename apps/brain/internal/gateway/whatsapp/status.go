package whatsapp

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

var _ gateway.StatusEditor = provider{}

// editFor is how long after a status message is posted it is still edited.
// WhatsApp takes an edit for 15 minutes (whatsmeow allows 20); a minute
// short of that leaves room for an edit's wait in the pace. Past it, the
// next line starts a new message.
const editFor = 14 * time.Minute

// EditPart ends the id of the part that edits a status message: the row's
// id and it, the same on every attempt.
const EditPart = ":edit"

// statusText is a run's status as Markdown: each thing it said, a
// delegate's under its name in italics, then its steps on one italic line.
func statusText(st *gateway.Status) string {
	var parts []string
	for _, l := range st.Said() {
		if l.By != "" {
			parts = append(parts, marked("_", l.By))
		}
		parts = append(parts, l.Text)
	}
	if steps := st.Steps(); steps != "" {
		// A step names its tool as code, which stays code in the italics.
		parts = append(parts, "_"+steps+"_")
	}
	return strings.Join(parts, "\n\n")
}

// statusMessage is a status in WhatsApp's marks, and whether it is one
// message.
func statusMessage(st *gateway.Status) (string, bool) {
	text := Format(statusText(st))
	return text, len(split(text, partRunes)) == 1
}

// EditStatus draws the run's status into the message posted as open.Ref,
// as an edit, which the phone marks "Edited" and does not ring for. One
// posted editFor ago or more is not edited, as WhatsApp would not take it.
func (provider) EditStatus(
	_ gateway.Channel, open gateway.OpenMessage, out gateway.Outbound, _ gateway.Credentials, now time.Time,
) (gateway.OutboundRequest, error) {
	if out.Status == nil {
		return gateway.OutboundRequest{}, errors.New("whatsapp: a status edit with no status")
	}
	to, err := conversation(out.Session.Ref)
	if err != nil {
		return gateway.OutboundRequest{}, err
	}
	if open.Ref == "" {
		return gateway.OutboundRequest{}, errors.New("whatsapp: a status edit names no message")
	}
	if now.Sub(open.At) >= editFor {
		return gateway.OutboundRequest{}, gateway.ErrNotEditable
	}
	text, ok := statusMessage(out.Status)
	if !ok {
		return gateway.OutboundRequest{}, gateway.ErrStatusFull
	}
	return request(Part{ID: out.ID + EditPart, To: to, Text: text, Edit: open.Ref})
}

// Landed tells a request where its message went, the id WhatsApp gave it,
// as an HTTP poster hands Accepted the answer's body: the socket's poster
// calls it for each part it sent, or found sent before.
func Landed(req gateway.OutboundRequest, id string) error {
	if req.Accepted == nil {
		return nil
	}
	return req.Accepted(http.StatusOK, []byte(id))
}

// posted reads where a message landed from what Landed handed it.
func posted(body []byte) string { return string(body) }

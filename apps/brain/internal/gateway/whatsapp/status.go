package whatsapp

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

var _ gateway.StatusEditor = provider{}

// editFor is how long after a status message is posted it is still edited.
// WhatsApp takes an edit for 15 minutes (whatsmeow allows 20). An edit
// built inside it waits at most the 2 s gap in the pace and is sent within
// its 10 s timeout, so it reaches WhatsApp by 14m12s; one held longer, over
// a cap or retried, is built, and checked, again. Past it, the next line
// starts a new message.
const editFor = 14 * time.Minute

// EditPart is in the id of the part that edits a status message: the row's
// id, it, and a hash of the words drawn. A retry drawing the same words is
// the same part, never sent twice; one drawing lines queued since is a new
// part and is sent, so no line is marked sent that was never shown.
const EditPart = ":edit:"

// editID is the id of the part that edits a status message to text.
func editID(id, text string) string {
	sum := sha256.Sum256([]byte(text))
	return id + EditPart + hex.EncodeToString(sum[:8])
}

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
// posted editFor ago or more is not edited, as WhatsApp would not take it,
// nor one whose age makes no sense, posted after now.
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
	if age := now.Sub(open.At); age < 0 || age >= editFor {
		return gateway.OutboundRequest{}, gateway.ErrNotEditable
	}
	text, ok := statusMessage(out.Status)
	if !ok {
		return gateway.OutboundRequest{}, gateway.ErrStatusFull
	}
	return request(Part{ID: editID(out.ID, text), To: to, Text: text, Edit: open.Ref})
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

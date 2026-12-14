package whatsapp

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.mau.fi/whatsmeow/types"

	"github.com/LaplacianAI/openarity/apps/brain/internal/approval"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

const (
	// partRunes is where a long reply is split. WhatsApp takes far more in
	// one message; a person reading a phone does not.
	partRunes = 4000

	// SendURL marks a part as the socket's to send. It is never dialled: the
	// HTTP poster would refuse a URL with no host.
	SendURL = "whatsapp:send"
)

// Part is one message to send, as the socket's Poster reads it.
type Part struct {
	// ID is the same on every attempt to send this part.
	ID string `json:"id"`
	// To is the conversation, as Map named it.
	To   string `json:"to"`
	Text string `json:"text"`
	// Quote is the message it answers, on the first part only.
	Quote string `json:"quote,omitempty"`
	// Mentions are the people the text names with @, by their address.
	Mentions []string `json:"mentions,omitempty"`
	// Poll, when set, makes this part a poll and not text: Text is empty.
	// Older parts have none, so they read as they always did.
	Poll *Poll `json:"poll,omitempty"`
	// File, when set, makes this part a document and not text: Text is
	// empty. The socket uploads it, then sends the message naming it.
	File *File `json:"file,omitempty"`
	// Edit, when set, makes this text an edit of the message WhatsApp gave
	// that id, a run's status message, rather than a message of its own.
	Edit string `json:"edit,omitempty"`
}

// File is a file a run sent, its bytes in the part (base64 in JSON).
type File struct {
	Name      string `json:"name"`
	MediaType string `json:"media_type"`
	Caption   string `json:"caption,omitempty"`
	// Size is the file's, whose bytes are the request's Stream: a part
	// names the file, never holds it.
	Size int64 `json:"size"`
	// Picture is a chart's picture, sent as an image to be seen in the
	// chat rather than a document to keep.
	Picture bool `json:"picture,omitempty"`
}

// Poll is a single-choice poll: the question, and the options a vote is
// matched against by their SHA-256, so they are sent exactly as given. An
// approval's and a surface's choice of one are both asked this way.
type Poll struct {
	Question string   `json:"question"`
	Options  []string `json:"options"`
}

// toolNameRunes bounds the tool's name in an approval's poll question, so the
// question stays within the pollQuestionMax WhatsApp takes.
const toolNameRunes = 200

// An approval's poll question is askHead, the tool, askMid, the code and
// askTail: "Allow create_issue on github? (7K2F)".
const (
	askHead = "Allow "
	askMid  = "? ("
	askTail = ")"
)

// If this does not compile, an approval's poll question can be longer than
// the pollQuestionMax WhatsApp takes: a negative constant is no uint.
const _ = uint(pollQuestionMax - len(askHead+askMid+askTail) - toolNameRunes - approval.CodeLength)

// PollQuestion is what an approval's poll asks: the tool as a person reads
// it, and the code.
func PollQuestion(tool, code string) string {
	name := []rune(approval.ToolName(tool))
	if len(name) > toolNameRunes {
		name = append(name[:toolNameRunes-1], '…')
	}
	return askHead + string(name) + askMid + code + askTail
}

// Reply is a run's answer, or a step of it, as parts: WhatsApp's own marks
// for the Markdown, split at 4,000 characters between lines where it can,
// and a code block cut in two closed and reopened. The same inputs split the
// same way, so a retry resumes at the part not sent.
func (provider) Reply(_ gateway.Channel, out gateway.Outbound, _ gateway.Credentials, _ time.Time) ([]gateway.OutboundRequest, error) {
	to, err := conversation(out.Session.Ref)
	if err != nil {
		return nil, err
	}
	if out.Kind == "file" {
		return filePart(to, out)
	}
	if out.Status != nil {
		// A run's status message, its first post: one past what a message
		// holds is sent as this row's own line below.
		if text, ok := statusMessage(out.Status); ok {
			req, err := request(Part{ID: out.ID + ":0", To: to, Text: text, Quote: out.InReplyTo})
			if err != nil {
				return nil, err
			}
			req.Posted, req.StatusDrawn = posted, true
			return []gateway.OutboundRequest{req}, nil
		}
	}
	// What a run showed is drawn in place of Text, the same surface in
	// words: its choice of one as a poll after the words.
	var poll *Poll
	switch {
	case out.Blocks != nil:
		// The brain's own message laid out; an approval's polls follow.
		out.Text, _ = surfaceText(&gateway.Shown{Blocks: out.Blocks})
	case out.Surface != nil:
		out.Text, poll = surfaceText(out.Surface)
	}
	hasWords := strings.TrimSpace(out.Text) != ""
	if !hasWords && poll == nil {
		return nil, errors.New("whatsapp: an empty reply")
	}
	var texts []string
	if hasWords {
		texts = split(Format(out.Text), partRunes)
	}
	reqs := make([]gateway.OutboundRequest, 0, len(texts)+1)
	for i, text := range texts {
		p := Part{ID: out.ID + ":" + strconv.Itoa(i), To: to, Text: text}
		if i == 0 {
			p.Quote = out.InReplyTo
		}
		req, err := request(p)
		if err != nil {
			return nil, err
		}
		if i == 0 && out.Status != nil {
			// Where it landed, so a status line sent as a message of its
			// own is still a status message the next line edits. Nothing
			// else is edited, so nothing else says.
			req.Posted = posted
		}
		reqs = append(reqs, req)
	}
	if poll != nil {
		req, err := request(Part{ID: out.ID + PollPart, To: to, Poll: poll})
		if err != nil {
			return nil, err
		}
		reqs = append(reqs, req)
	}
	// An approval is also asked by poll, one for each request the person
	// here may answer: a linked number cannot show buttons. Typing still
	// works, as the text says. A notice is only text, whatever Private and
	// Settled say: WhatsApp can neither answer privately nor take a poll away.
	if out.Kind == "approval" && out.Prompt != nil {
		for _, r := range out.Prompt.Requests {
			if !r.Ask || r.Code == "" {
				continue
			}
			p := Part{
				ID: out.ID + ":" + strconv.Itoa(len(reqs)), To: to,
				Poll: &Poll{Question: PollQuestion(r.Tool, r.Code), Options: gateway.PollOptions(r.Code)},
			}
			req, err := request(p)
			if err != nil {
				return nil, err
			}
			reqs = append(reqs, req)
		}
	}
	return reqs, nil
}

// conversation is a session's ref, checked to be an address WhatsApp sends to.
func conversation(ref string) (string, error) {
	j, err := types.ParseJID(ref)
	if err != nil || j.User == "" {
		return "", fmt.Errorf("whatsapp: %q is not a conversation", ref)
	}
	switch j.Server {
	case types.DefaultUserServer, types.HiddenUserServer, types.GroupServer:
		return j.ToNonAD().String(), nil
	default:
		return "", fmt.Errorf("whatsapp: %q is not a person or a group", ref)
	}
}

func request(p Part) (gateway.OutboundRequest, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return gateway.OutboundRequest{}, fmt.Errorf("whatsapp: encoding a part: %w", err)
	}
	return gateway.OutboundRequest{URL: SendURL, Body: b}, nil
}

// ReadPart is a part back from the request Reply or Notice built.
func ReadPart(req gateway.OutboundRequest) (Part, error) {
	if req.URL != SendURL {
		return Part{}, fmt.Errorf("whatsapp: %q is not a part to send", req.URL)
	}
	var p Part
	if err := json.Unmarshal(req.Body, &p); err != nil {
		return Part{}, fmt.Errorf("whatsapp: reading a part: %w", err)
	}
	kinds := 0
	for _, has := range []bool{p.Text != "", p.Poll != nil, p.File != nil} {
		if has {
			kinds++
		}
	}
	if p.ID == "" || p.To == "" || kinds != 1 || (p.File != nil && p.File.Size <= 0) {
		return Part{}, errors.New("whatsapp: a part with no id, address, or exactly one of text, a poll and a file")
	}
	if p.Edit != "" && (p.Text == "" || p.Quote != "") {
		return Part{}, errors.New("whatsapp: an edit that is not text alone")
	}
	if p.File != nil && (req.Stream == nil || req.Stream.Size != p.File.Size) {
		return Part{}, errors.New("whatsapp: a file part that does not stream its file")
	}
	if p.Poll != nil && (p.Poll.Question == "" || len(p.Poll.Options) < 2) {
		return Part{}, errors.New("whatsapp: a poll with no question or fewer than two options")
	}
	return p, nil
}

// split cuts text into parts of at most n characters: at the last line break
// that fits, else the last space, else wherever the limit falls. A part that
// ends inside a code block closes it, and the next reopens it.
func split(text string, n int) []string {
	var parts []string
	open := false
	for text != "" {
		head := ""
		if open {
			head = "```\n"
		}
		room := n - utf8.RuneCountInString(head) - len("\n```")
		if utf8.RuneCountInString(text) <= room+len("\n```") {
			if rest := strings.TrimRight(text, "\n "); rest != "" || head != "" {
				parts = append(parts, head+rest)
			}
			break
		}
		cut := cutAt(text, room)
		piece, rest := text[:cut], strings.TrimLeft(text[cut:], "\n ")
		if fences(piece)%2 == 1 != open {
			parts = append(parts, head+strings.TrimRight(piece, "\n")+"\n```")
			open = true
		} else {
			parts = append(parts, head+strings.TrimRight(piece, "\n "))
			open = false
		}
		text = rest
	}
	return parts
}

// cutAt is the byte offset to cut text at so the piece holds at most n
// characters, on a line break or a space when one is in its second half.
func cutAt(text string, n int) int {
	end, count := 0, 0
	for i := range text {
		if count == n {
			end = i
			break
		}
		count++
	}
	if end == 0 {
		return len(text)
	}
	if i := strings.LastIndexByte(text[:end], '\n'); i > end/2 {
		return i + 1
	}
	if i := strings.LastIndexByte(text[:end], ' '); i > end/2 {
		return i + 1
	}
	return end
}

// fences counts the code fences that open or close a block in s.
func fences(s string) int {
	n := 0
	for line := range strings.SplitSeq(s, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			n++
		}
	}
	return n
}

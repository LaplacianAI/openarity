package whatsapp

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	gwa "github.com/LaplacianAI/openarity/apps/brain/internal/gateway/whatsapp"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// Post sends one part through the channel's connection, at a person's pace:
// a pause after the last message to that chat, then typing, then the words;
// an edit of a status message has the pause and no typing, as nothing new
// appears. A part sent before, whose answer was lost, is not sent again.
// Either way the request is told the id the message has (gwa.Landed). Over
// a cap, or not connected, is an error the outbox retries.
func (a *Accounts) Post(ctx context.Context, channel uuid.UUID, req gateway.OutboundRequest) error {
	p, err := gwa.ReadPart(req)
	if err != nil {
		return fmt.Errorf("%w: %w", gateway.ErrUnsendable, err)
	}
	// ParseJID is lenient: "@@@" parses, as nobody. Only a person or a group
	// is someone to send to.
	to, err := types.ParseJID(p.To)
	if err != nil || to.User == "" || !sendable[to.Server] {
		return fmt.Errorf("%w: %q is not a person or a group", gateway.ErrUnsendable, p.To)
	}
	c := a.conn(channel)
	if c == nil {
		return errors.New("this role no longer holds the channel")
	}

	sent, err := a.store.WhatsAppPartSent(ctx, db.WhatsAppPartSentParams{ChannelID: channel, PartID: p.ID})
	switch {
	case err == nil:
		return gwa.Landed(req, sent)
	case !errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("reading whether the part was sent: %w", err)
	}

	cli := c.client()
	if cli == nil || !cli.IsConnected() {
		return errors.New("the number is not connected")
	}
	wait, err := a.pace.take(channel, to.String(), a.now())
	if err != nil {
		return err
	}
	if err := a.sleep(ctx, wait); err != nil {
		return err
	}
	if p.Edit == "" {
		_ = cli.SendChatPresence(ctx, to, types.ChatPresenceComposing, types.ChatPresenceMediaText)
		if err := a.sleep(ctx, typing(spoken(p), a.jitter())); err != nil {
			return err
		}
	}
	// A group's handles are tagged before the send's deadline starts, under
	// the read's own (groupReadFor): a read that hangs must not spend the time
	// the send is given. A poll or a file has no text, so it asks nothing.
	p.Text, p.Mentions = a.tags(ctx, c, cli, to, p)
	// The upload and the send have a deadline by size, as an HTTP post has:
	// one stuck would hold up every channel this process sends for.
	sendCtx, cancel := context.WithTimeout(ctx, req.Timeout())
	defer cancel()
	msg, err := a.message(sendCtx, c, cli, p, req.Stream)
	if err != nil {
		return err
	}
	if p.Edit != "" {
		msg = cli.BuildEdit(to, p.Edit, msg)
	}
	id := cli.GenerateMessageID()
	c.sending(id)
	resp, err := cli.SendMessage(sendCtx, to, msg, whatsmeow.SendRequestExtra{ID: id})
	if p.Edit == "" {
		_ = cli.SendChatPresence(ctx, to, types.ChatPresencePaused, types.ChatPresenceMediaText)
	}
	if err != nil {
		return fmt.Errorf("sending: %w", err)
	}
	if err := a.store.RecordWhatsAppPart(ctx, db.RecordWhatsAppPartParams{
		ChannelID: channel, PartID: p.ID, MessageID: resp.ID, Poll: p.Poll != nil,
	}); err != nil {
		// It went: an error here would send it again. A poll unrecorded is
		// one whose votes cannot be read back to its surface.
		a.logger.Error("whatsapp: recording a part sent; a retry may repeat it, and a vote on a poll is not matched",
			"channel_id", channel, "part_id", p.ID, "sent_message_id", resp.ID, "error", err)
	}
	return gwa.Landed(req, resp.ID)
}

// message is a part as WhatsApp sends it: a poll, a document or an image, or extended
// text with the people it mentions (tagged already, tags) and the message
// it quotes when this connection still remembers it. A quote it cannot
// draw is left out rather than shown empty. An edit's text quotes nothing:
// the message it edits keeps the quote it was posted with.
func (a *Accounts) message(ctx context.Context, c *conn, cli Client, p gwa.Part, file *gateway.Stream) (*waE2E.Message, error) {
	switch {
	case p.Poll != nil:
		// Single choice. whatsmeow keeps the poll's secret when it sends it,
		// which is what lets a vote on it be decrypted (SendMessage, send.go).
		return cli.BuildPollCreation(p.Poll.Question, p.Poll.Options, 1), nil
	case p.File != nil:
		return document(ctx, cli, p.File, file)
	}
	text, mentions := p.Text, p.Mentions
	ext := &waE2E.ExtendedTextMessage{Text: &text}
	ctxInfo := &waE2E.ContextInfo{}
	set := false
	if len(mentions) > 0 {
		ctxInfo.MentionedJID, set = mentions, true
	}
	if q, ok := c.quote(p.Quote); p.Quote != "" && ok {
		ctxInfo.StanzaID = &p.Quote
		ctxInfo.Participant = new(q.sender.String())
		ctxInfo.QuotedMessage = &waE2E.Message{Conversation: &q.text}
		set = true
	}
	if set {
		ext.ContextInfo = ctxInfo
	}
	return &waE2E.Message{ExtendedTextMessage: ext}, nil
}

// tags is a group part's text and the people it mentions: those the part
// names, and each handle in its text that is one of the group's members
// (tagMembers). A handle nobody in the group has stays plain text, as
// nobody is tagged by a guessed address. While the members cannot be read,
// those read last tag for a while, then nobody new is tagged, and the part
// still goes. A failed read is said once; parts that ask at the same moment
// may each say theirs. A direct chat is never asked about.
func (a *Accounts) tags(ctx context.Context, c *conn, cli Client, to types.JID, p gwa.Part) (string, []string) {
	if to.Server != types.GroupServer {
		return p.Text, p.Mentions
	}
	handles := gwa.Handles(p.Text)
	if len(handles) == 0 {
		return p.Text, p.Mentions
	}
	r := c.groupMembers(ctx, cli, to, a.now, a.groupReadFor)
	if r.failed != nil {
		var msg string
		switch {
		case r.by == nil:
			msg = "whatsapp: a group's members were not read; its handles are sent untagged"
		case r.old:
			msg = "whatsapp: a group's members were not read; its handles are tagged by the members read last"
		default:
			msg = "whatsapp: a group's members were not read; its handles are tagged by the members another part just read"
		}
		a.logger.WarnContext(ctx, msg, "channel_id", c.channel.ID, "error", r.failed)
	}
	return tagMembers(p, handles, r.by)
}

// document uploads a file and is the message naming it: a document, or an
// image for a chart's picture, which the chat shows. WhatsApp keeps
// what was uploaded only as long as a message names it, so an upload whose
// send fails is uploaded again on the retry. The file is read from the
// store as it is uploaded; whatsmeow encrypts it into a temporary file, as
// it must hash the whole before it uploads, and removes it after.
func document(ctx context.Context, cli Client, f *gwa.File, file *gateway.Stream) (*waE2E.Message, error) {
	if file == nil || file.Open == nil {
		return nil, fmt.Errorf("%w: the file %s was not given to send", gateway.ErrUnsendable, f.Name)
	}
	r, err := file.Open(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	kind := whatsmeow.MediaDocument
	if f.Picture {
		kind = whatsmeow.MediaImage
	}
	up, err := cli.UploadReader(ctx, r, nil, kind)
	if err != nil {
		return nil, fmt.Errorf("uploading %s: %w", f.Name, err)
	}
	// A store that handed back less than the file is not the file.
	if up.FileLength != uint64(f.Size) { //nolint:gosec // G115: a size is never negative here
		return nil, fmt.Errorf("uploading %s: read %d of its %d bytes", f.Name, up.FileLength, f.Size)
	}
	if f.Picture {
		img := &waE2E.ImageMessage{
			URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey,
			FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: &up.FileLength,
			Mimetype: &f.MediaType,
		}
		if f.Caption != "" {
			img.Caption = &f.Caption
		}
		return &waE2E.Message{ImageMessage: img}, nil
	}
	doc := &waE2E.DocumentMessage{
		URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey,
		FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: &up.FileLength,
		Mimetype: &f.MediaType, FileName: &f.Name, Title: &f.Name,
	}
	if f.Caption != "" {
		doc.Caption = &f.Caption
	}
	return &waE2E.Message{DocumentMessage: doc}, nil
}

// spoken is the words of a part, for how long typing them takes.
func spoken(p gwa.Part) string {
	switch {
	case p.Poll != nil:
		return p.Poll.Question
	case p.File != nil:
		return p.File.Caption
	}
	return p.Text
}

var sendable = map[string]bool{types.DefaultUserServer: true, types.HiddenUserServer: true, types.GroupServer: true}

var _ gateway.Poster = (*Accounts)(nil)

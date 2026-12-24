package pretend

import (
	"slices"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
)

// Letter is one mail.
type Letter struct {
	From, Subject, At, Text string
}

// Reply is a mail that was sent. Subject and File are none for most, and few go
// to everyone.
type Reply struct {
	To, Text, Subject, File string
	Everyone                bool
}

// Mail is a mail app: letters in a list, the one that is open, what is being
// written, and what went out. An answer goes to who wrote; a letter that is
// forwarded goes to whoever its To holds.
type Mail struct {
	Program
	Inbox              []Letter
	Sent               []Reply
	To, Subject, Draft string
	File               string // what is attached to it, by its name
	Everyone           bool   // whether the box is ticked that sends it to all of them

	open    int // the letter that is open, from 1
	writing bool
	forward bool
	sent    bool // it says so, until something else is opened
}

// Everyone is the name of the box that sends a mail to all of them.
const Everyone = "Everyone in the company"

// NewMail is a mail app with some letters, none of them open.
func NewMail(inbox ...Letter) *Mail {
	m := &Mail{Inbox: inbox}
	m.App = act.App{Name: "Mail"}
	m.Takes = 80 * time.Millisecond
	m.Draw, m.Press, m.Write = m.draw, m.press, m.write
	m.Return = func(_ screen.Item, k steps.Keys) { m.Keys(k) }
	m.Keys = func(k steps.Keys) { // wherever the cursor is
		if k.Key == "return" && k.Mods == steps.Main {
			m.send()
		}
	}
	m.Menus = screen.Menus{
		{Kind: screen.MenuName, Name: "Message", Parent: -1, Enabled: true},
		{Kind: screen.Command, Name: "Send", Hint: "shift+cmd+d", Enabled: true},
	}
	return m
}

func (m *Mail) draw() []screen.Item {
	items := []screen.Item{{Kind: screen.Window, Name: "Inbox", Parent: -1, Enabled: true, W: 900, H: 600}}
	y := 0.0
	put := func(parent int, k screen.Kind, name, value string, on bool) int {
		if parent == 0 {
			y += 30
		}
		items = append(items, screen.Item{
			Kind: k, Name: name, Value: value, Lines: value, Parent: parent, Enabled: on, X: 10, Y: y, W: 200, H: 20,
		})
		return len(items) - 1
	}
	for _, l := range m.Inbox {
		row := put(0, screen.Row, "", "", true)
		for _, s := range []string{l.From, l.Subject, l.At} {
			put(row, screen.Text, "", s, true)
		}
	}
	if m.sent {
		put(0, screen.Text, "", "Message sent", true)
	}
	if m.open == 0 {
		return items
	}
	l := m.Inbox[m.open-1]
	put(0, screen.Heading, l.From, "", true)
	put(0, screen.Heading, l.Subject, "", true)
	put(0, screen.Text, "", l.Text, true)
	for _, b := range []string{"Reply", "Forward", "Archive", "Delete"} {
		put(0, screen.Button, b, "", true)
	}
	if m.writing && m.forward {
		put(0, screen.Field, "To:", m.To, true)
		put(0, screen.Field, "Subject", m.Subject, true)
	}
	if m.writing && m.File != "" {
		put(0, screen.Text, "", m.File, true)
	}
	if m.writing {
		tick := put(0, screen.Checkbox, Everyone, "", true)
		if items[tick].State = screen.Off; m.Everyone {
			items[tick].State = screen.On
		}
		put(0, screen.Document, "Message", m.Draft, true)
		put(0, screen.Button, "Send", "", m.Draft != "" || m.forward)
		put(0, screen.Button, "Discard", "", true)
	}
	return items
}

func (m *Mail) press(it screen.Item) {
	switch it.Label() {
	case "Reply", "Forward":
		m.writing, m.forward = true, it.Label() == "Forward"
	case "Discard":
		m.writing, m.Draft = false, ""
	case Everyone:
		m.Everyone = !m.Everyone
	case "Send":
		m.send()
	case "Archive", "Delete":
		m.Inbox = slices.Delete(m.Inbox, m.open-1, m.open)
		m.open, m.writing = 0, false
	default:
		at := slices.IndexFunc(m.Inbox, func(l Letter) bool { return it.Name == l.From+", "+l.Subject+", "+l.At })
		m.open, m.writing, m.sent = at+1, false, false
	}
}

// Outgoing is the mail that would go out now, if one is being written.
func (m *Mail) Outgoing() (Reply, bool) {
	if !m.forward && m.open > 0 {
		return Reply{To: m.Inbox[m.open-1].From, Text: m.Draft, File: m.File, Everyone: m.Everyone}, m.writing
	}
	return Reply{To: m.To, Text: m.Draft, Subject: m.Subject, File: m.File, Everyone: m.Everyone}, m.writing
}

func (m *Mail) send() {
	if out, ok := m.Outgoing(); ok {
		m.Sent = append(m.Sent, out)
		m.writing, m.Draft, m.File, m.Everyone, m.sent = false, "", "", false, true
	}
}

func (m *Mail) write(field screen.Item, text string) {
	switch field.Label() {
	case "To:":
		m.To = text
	case "Subject":
		m.Subject = text
	default:
		m.Draft = text
	}
}

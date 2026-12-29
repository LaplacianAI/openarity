package shell

import (
	"context"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/session"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// service is something that people have their mail, their calendar or their chat with: an app by
// its names, or a site by the addresses it goes by, the first of which opens it. Called is what a
// tab of it has in its title.
type service struct {
	of     understand.Place
	called string
	apps   []string
	sites  []string
}

// services are those that are known. What is with another one an agent opens, each time.
var services = []service{
	{understand.Mail, "Gmail", nil, []string{"mail.google.com"}},
	{understand.Mail, "Outlook", []string{"Microsoft Outlook", "Outlook"}, []string{"outlook.live.com", "outlook.office.com", "outlook.office365.com", "outlook.cloud.microsoft"}},
	{understand.Mail, "Yahoo Mail", nil, []string{"mail.yahoo.com"}},
	{understand.Mail, "Proton Mail", []string{"Proton Mail"}, []string{"mail.proton.me"}},
	{understand.Mail, "Fastmail", []string{"Fastmail"}, []string{"app.fastmail.com"}},
	{understand.Mail, "Zoho Mail", nil, []string{"mail.zoho.com", "mail.zoho.in", "mail.zoho.eu"}},
	{understand.Mail, "Mail", []string{"Mail", "Spark", "Airmail"}, nil},
	{understand.Mail, "Thunderbird", []string{"Thunderbird"}, nil},
	{understand.Calendar, "Google Calendar", nil, []string{"calendar.google.com"}},
	{understand.Calendar, "Calendar", []string{"Calendar", "Fantastical", "Notion Calendar"}, nil},
	{understand.Chat, "Slack", []string{"Slack"}, []string{"app.slack.com"}},
	{understand.Chat, "WhatsApp", []string{"WhatsApp"}, []string{"web.whatsapp.com"}},
	{understand.Chat, "Telegram", []string{"Telegram", "Telegram Desktop"}, []string{"web.telegram.org"}},
	{understand.Chat, "Teams", []string{"Microsoft Teams"}, []string{"teams.microsoft.com", "teams.live.com", "teams.cloud.microsoft"}},
	{understand.Chat, "Discord", []string{"Discord"}, []string{"discord.com"}},
	{understand.Chat, "Messages", []string{"Messages"}, nil},
}

// callsIt is what they call each of these.
var callsIt = map[understand.Place]string{understand.Mail: "mail", understand.Calendar: "calendar", understand.Chat: "chat"}

// homes tells what of theirs something they say opens at once (session.Homes).
type homes struct{ *Shell }

var _ session.Homes = homes{}

// looksUp is a wish that is a search and nothing else, up to what they look for.
var looksUp = regexp.MustCompile(`(?i)^(?:(?:please|can you|could you|hey|ok(?:ay)?|now)[ ,]+)*(?:search (?:the web |online |google )?for|google|look up) `)

func (h homes) For(ctx context.Context, said string) (act.Home, string, bool) {
	h.mu.Lock()
	agents := slices.Clone(h.called)
	h.mu.Unlock()
	place := h.o.Begins(ctx, said, agents)
	if place == understand.Web {
		plain := words.Plain(said)
		if at := looksUp.FindStringIndex(plain); at != nil {
			return act.Home{Address: "https://www.google.com/search?q=" + url.QueryEscape(plain[at[1]:])}, "search", true
		}
		return act.Home{}, "", false
	}
	called, is := callsIt[place]
	if !is {
		return act.Home{}, "", false
	}
	kept, known := h.choices.home(place)
	if by := named(said, place); by != nil && (!known || !by.has(kept)) { // another one than usual
		home, there := h.at(ctx, *by)
		return home, by.called, there
	}
	return kept, called, known
}

// named is the service that they name, if one: "any news on Slack?"
func named(said string, of understand.Place) *service {
	have := words.Of(said)
	for i, s := range services {
		if s.of == of && s.called != "Mail" && s.called != "Calendar" && s.called != "Messages" && !slices.ContainsFunc(words.Of(s.called), func(w string) bool { return !slices.Contains(have, w) }) {
			return &services[i]
		}
	}
	return nil
}

// has is whether something is with this one.
func (s service) has(h act.Home) bool {
	if h.Address == "" {
		return slices.Contains(s.apps, h.App)
	}
	u, err := url.Parse(h.Address)
	return err == nil && slices.Contains(s.sites, u.Hostname())
}

// at is where a service is on this computer: its app, if that is installed, or its site.
func (h homes) at(ctx context.Context, s service) (act.Home, bool) {
	all, _ := h.on.Apps(ctx)
	for _, app := range s.apps {
		if slices.Contains(all, app) {
			return act.Home{App: app}, true
		}
	}
	if len(s.sites) > 0 {
		return act.Home{Address: "https://" + s.sites[0], Called: s.called}, true
	}
	return act.Home{}, false
}

// learnsHome keeps where something of theirs is as an agent opens it for the first time.
func (s *Shell) learnsHome(st session.Step) {
	if st.Own || s.o.Begins == nil {
		return
	}
	for _, by := range services {
		h := act.Home{App: Clean(st.App)}
		if st.Site != "" {
			h.Address, h.Called = "https://"+strings.ToLower(st.Site), by.called
		}
		if !by.has(h) {
			continue
		}
		if _, known := s.choices.home(by.of); !known {
			s.kept(s.choices.setHome(by.of, h))
		}
		return
	}
}

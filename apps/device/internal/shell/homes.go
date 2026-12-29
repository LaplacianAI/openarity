package shell

import (
	"cmp"
	"context"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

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

// learnsHome keeps where something of theirs is as an agent opens it for the first time, or
// another one than before after they said that it was wrong: "No, open it in Chrome".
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
		if was, known := s.choices.home(by.of); !known || !by.has(was) && understand.Corrects(s.lastSaid()) {
			err := s.choices.setHome(by.of, h)
			s.change(func() { s.now.Homes = s.homesNow() })
			s.kept(err)
		}
		return
	}
}

// lastSaid is what they said last, as it is on show.
func (s *Shell) lastSaid() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range slices.Backward(s.now.Talk) {
		if e.Kind == Said {
			return e.Text
		}
	}
	return ""
}

// byThemselves are the things that open by themselves, in the order that they are shown in.
var byThemselves = []understand.Place{understand.Mail, understand.Calendar, understand.Chat}

// couldBe is all that something of theirs could be at here, by the name that each is shown by.
func (s *Shell) couldBe(of understand.Place) (all []act.Home) {
	for _, by := range services {
		if by.of != of {
			continue
		}
		for _, app := range by.apps {
			if slices.Contains(s.apps, app) {
				all = append(all, act.Home{App: app})
			}
		}
		if len(by.sites) > 0 {
			all = append(all, act.Home{Address: "https://" + by.sites[0], Called: by.called})
		}
	}
	return all
}

// shownAs is what a place is called: "Slack app", or "Gmail, in Chrome".
func shownAs(h act.Home) string {
	if h.Address == "" {
		return Clean(h.App) + " app"
	}
	return Clean(h.Called + ", in " + cmp.Or(strings.TrimPrefix(h.App, "Google "), "your browser"))
}

// homesNow is where their things are, as it is shown. The lock is held.
func (s *Shell) homesNow() (all []Home) {
	if s.o.Begins == nil {
		return nil
	}
	for _, of := range byThemselves {
		at := Home{Of: of, Could: []string{}}
		if h, known := s.choices.home(of); known {
			at.Is = shownAs(h)
		}
		for _, h := range s.couldBe(of) {
			at.Could = append(at.Could, shownAs(h))
		}
		all = append(all, at)
	}
	return all
}

// looksAtApps sees which apps are installed, unless that was seen so lately.
func (s *Shell) looksAtApps(ctx context.Context, lately time.Duration) {
	s.mu.Lock()
	known := s.looked.Add(lately).After(time.Now())
	if !known {
		s.looked = time.Now()
	}
	s.mu.Unlock()
	if known {
		return
	}
	if apps, err := s.on.Apps(ctx); err == nil {
		s.change(func() { s.apps = apps; s.now.Homes = s.homesNow() })
	}
}

// appIn is the app that they want opened, where they say nothing more than that, or none.
func (s *Shell) appIn(said string) string {
	called := understand.App(said)
	s.mu.Lock()
	defer s.mu.Unlock()
	if called == "" {
		return ""
	}
	return act.AppOf(s.apps, called)
}

// opensApp opens one, with no agent, and is whether that was done.
func (s *Shell) opensApp(ctx context.Context, on *session.Session, app, said string) bool {
	s.change(func() { s.begins(said) })
	return on.OpensApp(ctx, app, said) == nil
}

// settlesHome is that something of theirs is elsewhere, by the name that is shown as, or that
// nobody is to know where. With no such thing they only look, and then it is seen what is
// installed by now.
func (s *Shell) settlesHome(ctx context.Context, of understand.Place, to string) {
	if of == "" {
		s.looksAtApps(ctx, 0)
		return
	}
	s.mu.Lock()
	could := s.couldBe(of)
	s.mu.Unlock()
	var err error
	if at := slices.IndexFunc(could, func(h act.Home) bool { return shownAs(h) == to }); at >= 0 {
		err = s.choices.setHome(of, could[at])
	} else if to == "" {
		err = s.choices.forgetHome(of)
	}
	s.change(func() { s.now.Homes = s.homesNow() })
	s.kept(err)
}

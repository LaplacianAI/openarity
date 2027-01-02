package shell

import (
	"cmp"
	"context"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/session"
)

// Wherever they let agents see an app, a picture of its window goes along. Where it names nothing, agents
// work by that alone, and with the person's mouse. This is what the person is asked and shown of it.

// aimsFor is how long a ring shows where the mouse did something.
const aimsFor = 1500 * time.Millisecond

// Aim is where something is done with their mouse, from the top left of the screen, and where a
// drag ends. Each has a number of its own: two clicks may be at one place.
type Aim struct {
	ID  int     `json:"id"`
	X   float64 `json:"x"`
	Y   float64 `json:"y"`
	ToX float64 `json:"toX,omitempty"`
	ToY float64 `json:"toY,omitempty"`
}

// Waits is that they have the mouse, and that Who goes on in App once they leave it alone.
type Waits struct {
	Who string `json:"who"`
	App string `json:"app"`
}

// MaySee is as act.Person says. Agent is who wants to see it.
func (p person) MaySee(ctx context.Context, agent string, app act.App, _ bool) (bool, error) {
	name := Clean(app.Name)
	if yes, asked := p.choices.sees(name); asked {
		return yes, nil
	}
	if p.Sees(app) { // they are asked for none
		return true, nil
	}
	over, err := p.turns(ctx)
	if err != nil {
		return false, err
	}
	defer over()
	if yes, asked := p.choices.sees(name); asked { // for another agent, a moment ago
		return yes, nil
	}
	q := act.Question{Text: "Let agents see " + name + "?", Yes: "Let them see it"}
	a, err := p.puts(ctx, &Ask{
		Title: q.Text, Yes: q.Yes, No: "Not now", App: name,
		Body:  []Part{{Text: cmp.Or(Clean(agent), "An agent") + " needs more than the names in its window. A picture of it then goes along with what you say and with each look, and they work with your mouse there."}},
		Small: aPicture,
	}, q, nil)
	if err != nil {
		return false, err
	}
	if a.Said != "" { // another wish, which is neither
		session.Other(ctx)
		if _, team, _ := p.session(); team != nil {
			go p.says(team, a.Said, a.Aloud, nil)
		}
		return false, nil
	}
	p.showsIt(name, a.Yes)
	return a.Yes, nil
}

// aPicture is what they are told of a picture before they say yes to it.
const aPicture = "The picture shows this window alone, with only password boxes painted over. It goes to your team’s model, and Openarity deletes it some minutes after they are done. Deleting, sending and paying ask you each time."

func (p person) Sees(app act.App) bool {
	if may, asked := p.choices.of(Clean(app.Name)); asked && !may {
		return false // nor is one seen that they do not want used
	}
	yes, asked := p.choices.sees(Clean(app.Name))
	may, _ := p.choices.lets(yes, asked, time.Now())
	return may
}

// showsIt is that agents may see an app's window, or may not.
func (s *Shell) showsIt(app string, yes bool) {
	if app = Clean(app); app == "" {
		return
	}
	err := s.choices.setSees(app, yes)
	if !yes && s.o.Reel != nil {
		s.o.Reel.Stale()
	}
	s.change(func() { s.now.Apps = s.choices.apps() })
	s.kept(err)
}

func (p person) NoPictures() {
	p.change(func() {
		for _, e := range p.now.Talk {
			if e.Do == DoPictures {
				return
			}
		}
		p.notes(Entry{Title: "The system has to allow pictures too", Text: "Switch Openarity on in the list that opens. It records no sound.", Do: DoPictures})
	})
}

func (p person) Waits(agent string, app act.App, yes bool) {
	what, took := "it waits until they leave the computer to it", time.Duration(0)
	p.change(func() {
		if p.now.Waits = nil; yes {
			p.now.Waits, p.waitsSince = &Waits{Who: cmp.Or(Clean(agent), "Your agent"), App: Clean(app.Name)}, time.Now()
			return
		}
		what, took = "it waited for that", time.Since(p.waitsSince)
	})
	if p.o.Took != nil { // as it begins too: the app may be quit meanwhile
		p.o.Took(what, took)
	}
}

func (p person) Aims(m act.Mouse) {
	id := 0
	p.change(func() {
		p.ids++
		id = p.ids
		p.now.Aim = &Aim{ID: id, X: m.X, Y: m.Y, ToX: m.ToX, ToY: m.ToY}
	})
	time.AfterFunc(aimsFor, func() {
		p.change(func() {
			if p.now.Aim != nil && p.now.Aim.ID == id {
				p.now.Aim = nil
			}
		})
	})
}

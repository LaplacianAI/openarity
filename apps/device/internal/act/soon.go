package act

import (
	"cmp"

	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
)

// Soon is what a step of an agent is about to do, in words for the person: "Presses
// “Reply”". It is none for what is no step, or does nothing to the computer. What was
// done is for Person.Did.
func Soon(list screen.List, line string) string {
	s, err := steps.Parse(line)
	if err != nil {
		return ""
	}
	it, ok := list.Pick(s.On.Item, s.On.Name)
	switch s.Verb {
	case steps.Press:
		if ok {
			return "Presses " + called(it)
		}
		if s.On.Name != "" {
			return "Presses " + quote(s.On.Name)
		}
	case steps.Open:
		if name := cmp.Or(it.Label(), s.On.Name, s.Text); name != "" {
			return "Opens " + quote(head(name))
		}
	case steps.Type, steps.Add:
		return "Writes " + screen.Quote(s.Text, wordsMost)
	case steps.Enter:
		return "Presses return"
	case steps.Menu:
		return "Chooses " + quote(s.Text)
	case steps.Key:
		return "Presses " + screen.Quote(s.Text, besideMost)
	case steps.Scroll:
		return "Scrolls"
	case steps.Web:
		if u, err := asAddress(s.Text); err == nil {
			return "Opens " + site(u.Hostname())
		}
	case steps.Click, steps.DoubleClick, steps.RightClick, steps.Hover, steps.Drag:
		if does := map[steps.Verb]string{
			steps.Click: "Clicks", steps.DoubleClick: "Double-clicks", steps.RightClick: "Right-clicks", steps.Hover: "Points at", steps.Drag: "Drags it",
		}[s.Verb]; s.Text != "" {
			return does + " " + quote(s.Text)
		}
	case steps.Look, steps.See, steps.Say:
	}
	return ""
}

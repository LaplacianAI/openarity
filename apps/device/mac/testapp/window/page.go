//go:build darwin

package window

import (
	"fmt"
	"html"
	"strings"

	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// page is a web page, where item i is one: its name is the title and its value the
// address. What a box holds is no part of it, or it would be another page with each
// letter.
func page(items []screen.Item, i int) string {
	if items[i].Kind != screen.Page {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<!doctype html><title>%s</title><script>
const did = (what, i, text) => webkit.messageHandlers.did.postMessage([what, i, text || ""]);
const hold = all => all.forEach(([i, v]) => { const e = document.getElementById("i" + i); if (e && "value" in e && e.value !== v) e.value = v });
</script><body style="font:14px system-ui">`, html.EscapeString(items[i].Name))
	for at, t := range items {
		if t.Parent != i {
			continue
		}
		name, holds := html.EscapeString(t.Name), html.EscapeString(t.Value)
		box := fmt.Sprintf(`id=i%d aria-label="%s" oninput="did(%d,%d,this.value)"`, at, name, wrote, at)
		line := fmt.Sprintf(`<input %s onkeydown="if(event.key=='Enter')did(%d,%d)">`, box, entered, at)
		switch t.Kind {
		case screen.Heading:
			fmt.Fprintf(&b, "<h1>%s</h1>", html.EscapeString(t.Says()))
		case screen.Text:
			if t.Hint == "takes a click" { // as the entries of many a list do, which tell nobody of it
				fmt.Fprintf(&b, `<div onmousedown="did(%d,%d)"><span>%s</span></div>`, pressed, at, holds)
				continue
			}
			fmt.Fprintf(&b, "<p>%s</p>", holds)
		case screen.Button:
			style := ""
			if t.Hint == "hidden" { // from their eyes, and not from those that read by name
				style = ` style="position:absolute;left:-9999px;width:1px;height:1px;padding:0;border:0;overflow:hidden"`
			}
			fmt.Fprintf(&b, `<button%s onclick="did(%d,%d)">%s</button>`, style, pressed, at, name)
		case screen.Link:
			fmt.Fprintf(&b, `<p><a href="%s" onclick="did(%d,%d);return false">%s</a></p>`, html.EscapeString(t.To), pressed, at, name)
		case screen.Checkbox:
			fmt.Fprintf(&b, `<label><input type=checkbox onclick="did(%d,%d)">%s</label>`, pressed, at, name)
		case screen.Field:
			b.WriteString(line)
		case screen.Search:
			b.WriteString(strings.Replace(line, "<input", "<input type=search", 1))
		case screen.Password:
			b.WriteString(strings.Replace(line, "<input", "<input type=password value=secret", 1))
		case screen.Document:
			if t.Hint == "styled" { // as the message of a mail is: what is told of it has how it is set
				fmt.Fprintf(&b, `<div contenteditable role=textbox aria-multiline=true aria-label="%s" oninput="did(%d,%d,this.innerHTML)">%s</div>`, name, wrote, at, t.Value)
				continue
			}
			fmt.Fprintf(&b, `<textarea %s rows=4 cols=50></textarea>`, box)
		case screen.Window, screen.Dialog, screen.Page, screen.Choice, screen.Row, screen.Image, screen.MenuName, screen.Menu, screen.Command, screen.Group:
		}
	}
	return b.String()
}

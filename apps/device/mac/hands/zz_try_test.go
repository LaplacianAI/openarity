//go:build darwin

package hands_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/mac/hands"
)

func TestZZChrome(t *testing.T) {
	besides(t)
	const chrome = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
	dir, err := os.MkdirTemp("", "zz")
	if err != nil {
		t.Fatal(err)
	}
	page := filepath.Join(dir, "page.html")
	if err := os.WriteFile(page, []byte(`<!doctype html><title>Tickets</title><h1>Two are left</h1>
<input aria-label=Name value="Sam Lee"><textarea aria-label=Message>Dear Priya,
Friday.</textarea>
<div contenteditable role=textbox aria-label=Plain>Dear Priya, plain</div>
<div contenteditable role=textbox aria-label=Bold>Dear <b>Priya</b>,</div>
<div contenteditable role=textbox aria-label=Reply><div><br></div><div class=q><div>On Monday <b>Dana</b> wrote:</div><blockquote>Does <a href="https://example.com/">Friday</a> work?</blockquote></div></div>
<div contenteditable role=textbox aria-label=Signed><div>Hello</div><div>-- <br>Sam <i>Lee</i></div></div>
<div contenteditable role=textbox aria-label=Empty></div>
<div contenteditable role=textbox aria-label=Broken><p><br></p></div>
<div contenteditable role=textbox aria-label=Picture><div><img alt=cat width=20 height=20 src="data:image/gif;base64,R0lGODlhAQABAAAAACw="></div></div>
<iframe srcdoc="<body contenteditable role=textbox aria-label=Framed>In a frame <b>here</b></body>" title=frame></iframe>
<button onclick="document.title='bought'">Buy</button>`), 0o600); err != nil {
		t.Fatal(err)
	}
	c := exec.CommandContext(t.Context(), chrome, "--user-data-dir="+dir, "--no-first-run", "--no-default-browser-check", "--disable-sync", "--use-mock-keychain", "file://"+page)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Process.Kill(); _ = c.Wait() })
	app, h := act.App{PID: c.Process.Pid, Name: "Google Chrome", Kind: act.Browser}, hands.New()
	defer h.Close()
	for began := time.Now(); time.Since(began) < 40*time.Second; time.Sleep(200 * time.Millisecond) {
		if v, err := h.Read(t.Context(), app); err == nil && v.First(screen.Page) >= 0 {
			fmt.Fprintln(os.Stderr, v.List().Text)
			break
		}
	}
	time.Sleep(time.Second)
	for _, name := range []string{"Name", "Message", "Plain", "Bold", "Reply", "Signed", "Empty", "Broken", "Picture", "Framed"} {
		v, err := h.Read(t.Context(), app)
		if err != nil {
			t.Error(err)
			continue
		}
		for _, it := range v {
			if it.Name == name && it.Kind.TakesText() {
				n := len([]rune(it.Lines))
				hands.ZZ(h, t.Context(), app, it, n, 0)
				began := time.Now()
				err := h.Write(t.Context(), app, it, n, "\nNew.\nMore.")
				time.Sleep(300 * time.Millisecond)
				v, _ := h.Read(t.Context(), app)
				for _, now := range v {
					if now.Name == name && now.Kind.TakesText() {
						fmt.Fprintf(os.Stderr, "  written %v after %s: %q\n", err, time.Since(began)-300*time.Millisecond, now.Lines)
						hands.ZZ(h, t.Context(), app, now, 0, 0)
					}
				}
			}
		}
	}
	for range 1 {
		v, _ := h.Read(t.Context(), app)
		fmt.Fprintln(os.Stderr, v.List().Text)
	}
}

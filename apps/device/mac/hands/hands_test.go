//go:build darwin

package hands_test

import (
	"os"
	"os/exec"
	"testing"

	"github.com/LaplacianAI/openarity/apps/device/internal/act/handstest"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/mac/hands"
	"github.com/LaplacianAI/openarity/apps/device/mac/testapp/window"
)

// beside is whether the window is one of another program, as all are that hands
// work outside of a test. That takes the leave to use Accessibility, and shows
// windows, so it is asked for: DEVICE_TEST_SCREEN=1.
var beside = os.Getenv("DEVICE_TEST_SCREEN") != ""

func TestMain(m *testing.M) {
	if os.Getenv("DEVICE_TEST_WINDOW") != "" { // this is that other program
		window.Serve(os.Stdin, os.Stdout)
		return
	}
	run := window.Main
	if beside {
		run = hands.Main
	}
	code := 1
	run(func() { code = m.Run() })
	os.Exit(code)
}

// desk is the hands and the window they work.
type desk struct {
	*hands.Hands
	*window.Window
}

func (d desk) Close() { d.Hands.Close(); d.Window.Close() }

func show(t *testing.T, p *pretend.Program, language ...string) desk {
	t.Helper()
	d := desk{Hands: hands.New()}
	if !beside {
		d.Window = window.Show(p)
	} else {
		if !hands.Allowed() {
			t.Fatal("DEVICE_TEST_SCREEN needs Accessibility to be allowed for what starts the tests")
		}
		c := exec.CommandContext(t.Context(), os.Args[0], language...) //nolint:gosec // this test itself
		c.Env = append(os.Environ(), "DEVICE_TEST_WINDOW=1")
		var err error
		if d.Window, err = window.Beside(p, c); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(d.Close)
	return d
}

func TestTheHandsDoWhatHandsDo(t *testing.T) {
	handstest.Run(t, func(t *testing.T, p *pretend.Program) handstest.Desk { return show(t, p) })
}

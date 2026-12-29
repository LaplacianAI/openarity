package local

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// With a real engine and its model, how well both are told: DEVICE_TEST_ENGINE is where
// llama.cpp's server lies, and DEVICE_TEST_MODEL the model. For a new one of either, or a
// new way to ask.
func TestTheModelItself(t *testing.T) {
	engine, model := os.Getenv("DEVICE_TEST_ENGINE"), os.Getenv("DEVICE_TEST_MODEL")
	if engine == "" || model == "" {
		t.Skip("DEVICE_TEST_ENGINE and DEVICE_TEST_MODEL are not set")
	}
	self, _ := os.Executable()
	m := &Model{Engine: Start(t.Context(), []string{self, "guard"}, serves(engine, model), "/health")}
	began := time.Now()
	client(t, m.Engine)
	t.Logf("ready after %s", time.Since(began).Round(time.Millisecond))

	type row struct {
		Said, App, Title, Button string
		Place                    understand.Place
		Window, Risky            bool
		Names                    []string
	}
	rows := func(file string) (all []row) {
		f, err := os.Open("../understand/testdata/" + file)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		for lines := bufio.NewScanner(f); lines.Scan(); {
			var r row
			if err := json.Unmarshal(lines.Bytes(), &r); err != nil {
				t.Fatal(err)
			}
			all = append(all, r)
		}
		return all
	}
	var needed, forNothing, asked int
	began = time.Now()
	for _, r := range rows("window.jsonl") {
		if r.App == "" {
			continue
		}
		asked++
		front := func(context.Context) (act.Sight, error) {
			return act.Sight{App: act.App{Name: r.App}, Title: r.Title, Names: r.Names}, nil
		}
		switch about := (understand.Window{Model: m}).About(t.Context(), r.Said, front); {
		case about && r.Window:
			needed++
		case about:
			forNothing++
		}
	}
	t.Logf("windows: %d of 60 needed, %d of 60 for nothing, %s each", needed, forNothing, (time.Since(began) / time.Duration(asked)).Round(time.Millisecond))
	if needed < 52 || forNothing > 22 {
		t.Errorf("%d of 60 that were needed go along, and %d of 60 for nothing; it was 55 and 19", needed, forNothing)
	}
	opened, wrongly := 0, 0
	began = time.Now()
	for _, r := range rows("places.jsonl") {
		at := understand.Places{Model: m, Agents: func() []string { return []string{"Coder", "Research"} }}.Of(t.Context(), r.Said)
		if at == understand.Nowhere {
			continue
		}
		if opened++; at != r.Place {
			wrongly++
			t.Logf("%q opens %s", r.Said, at)
		}
	}
	t.Logf("places: %d of 87 opened, %d of these wrongly, %s each", opened, wrongly, (time.Since(began) / 150).Round(time.Millisecond))
	if opened < 52 || wrongly > 2 {
		t.Errorf("%d of 87 places are opened, and %d of these wrongly; it was 55 and 1", opened, wrongly)
	}
	judge, found, missed, right, all := &understand.Judge{Model: m}, 0, 0, 0, 0
	for _, r := range rows("buttons.jsonl") {
		is, err := judge.Risky(t.Context(), act.App{Name: r.App}, r.Button)
		if err != nil {
			t.Fatal(err)
		}
		switch all++; {
		case is == r.Risky:
			right++
		case r.Risky:
			missed++
			t.Logf("missed: %s, %s", r.App, r.Button)
		}
		if is && r.Risky {
			found++
		}
	}
	t.Logf("buttons: %d of %d right; of those that matter %d found, %d missed", right, all, found, missed)
	if right < 75 || missed > 8 {
		t.Errorf("%d of %d buttons are right, and %d of those that matter are missed; it was 75 and 8", right, all, missed)
	}
}

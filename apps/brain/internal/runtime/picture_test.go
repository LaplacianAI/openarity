package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

// pictureFixture is a channel run's show with somewhere to keep a picture
// and a channel whose chat shows pictures.
type pictureFixture struct {
	*replyFixture
	sends  *fileSends
	rows   *fileRows
	log    *bytes.Buffer
	kicked []string
	// before is how many file replies were queued when the words were.
	before int
}

func newPictureFixture(t *testing.T) *pictureFixture {
	t.Helper()
	f := &pictureFixture{replyFixture: newReplyFixture(toChannel), rows: &fileRows{}, log: &bytes.Buffer{}}
	f.run.SessionID = uuid.New()
	f.run.ReplyToChannel = true
	f.sends = &fileSends{fakeStore: f.fixture.store, reach: db.GetSessionFileReachRow{Provider: "telegram", Postable: true}, inserted: 1}
	logger := slog.New(slog.NewTextHandler(f.log, nil))
	f.builder.WithToolFiles(ToolFiles{Store: f.rows, Objects: f.objects, Logger: logger})
	f.builder.WithFileSends(FileSends{
		Store: f.sends, MaxFile: func(string) int64 { return 50_000_000 },
		Pictures: func(p string) bool { return p == "telegram" }, Logger: logger,
	})
	f.builder.kickFile = func(_ uuid.UUID, call string) { f.kicked = append(f.kicked, call) }
	f.before = -1
	f.store.block = func(db.InsertSaidReplyParams) { f.before = f.sends.written() }
	return f
}

const titledChart = `{"components":[{"id":"root","component":"Chart","kind":"bar","title":"Spend by agent","unit":"USD",` +
	`"categories":["Triage","Digest"],"series":[{"name":"Spend","values":[12,41.5]}]}]}`

// A chart on a channel whose chat shows pictures is drawn, kept as the conversation's
// file and queued as a picture captioned by its title, before its words, so
// the chat shows the chart and then its numbers.
func TestOnAChannelAChartIsSentAsAPictureBeforeItsWords(t *testing.T) {
	f := newPictureFixture(t)
	if got, err := f.show(t, titledChart); err != nil || got != shownDone {
		t.Fatalf("show = %q, %v", got, err)
	}
	if len(f.rows.rows) != 1 {
		t.Fatalf("kept %+v, want the picture", f.rows.rows)
	}
	kept := f.rows.rows[0]
	if kept.Filename != "chart.png" || kept.MediaType != "image/png" || kept.Tool == nil || *kept.Tool != ShowToolName ||
		kept.CallID == nil || *kept.CallID != "c1" || kept.SessionID != f.run.SessionID {
		t.Errorf("kept as %+v", kept)
	}
	if len(f.sends.replies) != 1 {
		t.Fatalf("file replies %+v, want one", f.sends.replies)
	}
	r := f.sends.replies[0]
	if r.RunID != f.run.ID || r.CallID != "c1" {
		t.Errorf("file reply %+v", r)
	}
	var d struct {
		Caption string `json:"caption"`
		Picture bool   `json:"picture"`
	}
	if err := json.Unmarshal(r.Detail, &d); err != nil || d.Caption != "Spend by agent" || !d.Picture {
		t.Errorf("detail %s (%v)", r.Detail, err)
	}
	if f.before != 1 {
		t.Errorf("%d file replies were queued when the words were, want the picture first", f.before)
	}
	if len(f.store.replies) != 1 || !strings.HasPrefix(f.store.replies[0].Text, "Spend by agent (USD)") {
		t.Errorf("words %+v", f.store.replies)
	}
	if len(f.kicked) != 1 || f.kicked[0] != "c1" {
		t.Errorf("kicked %v, want the picture sent now", f.kicked)
	}
	if !slices.Equal(f.sends.sent, []uuid.UUID{r.AttachmentID}) {
		t.Errorf("marked %v as the conversation's, want the picture", f.sends.sent)
	}
	if f.log.Len() != 0 {
		t.Errorf("logged %s", f.log)
	}
}

// A chart with no title has a picture with no caption.
func TestAChartWithNoTitleHasAPictureWithNoCaption(t *testing.T) {
	f := newPictureFixture(t)
	if _, err := f.show(t, smallChart); err != nil {
		t.Fatal(err)
	}
	if len(f.sends.replies) != 1 || string(f.sends.replies[0].Detail) != `{"caption":"Spend","picture":true}` {
		t.Fatalf("file replies %+v", f.sends.replies)
	}
	f = newPictureFixture(t)
	if _, err := f.show(t, strings.Replace(smallChart, `"title":"Spend",`, "", 1)); err != nil {
		t.Fatal(err)
	}
	if len(f.sends.replies) != 1 || string(f.sends.replies[0].Detail) != `{"picture":true}` {
		t.Errorf("file replies %+v", f.sends.replies)
	}
}

// What has no chart, or a chart in a script the picture cannot draw, sends
// its words alone, and nothing is kept or warned of.
func TestNoPictureWhereThereIsNoChartToDraw(t *testing.T) {
	for name, args := range map[string]string{
		"no chart": showText,
		"a chart in a script the font lacks": `{"components":[{"id":"root","component":"Chart","kind":"bar",` +
			`"categories":["研究","分类"],"series":[{"name":"Spend","values":[12,41.5]}]}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newPictureFixture(t)
			if _, err := f.show(t, args); err != nil {
				t.Fatal(err)
			}
			if len(f.rows.rows) != 0 || f.sends.written() != 0 || len(f.store.replies) != 1 || f.log.Len() != 0 {
				t.Errorf("kept %d, file replies %d, words %d, log %q", len(f.rows.rows), f.sends.written(), len(f.store.replies), f.log)
			}
		})
	}
}

// A picture not drawn, kept or queued leaves the words to say the chart:
// show still shows it, and the failure is logged once, not told the model.
func TestAPictureThatFailsLeavesTheWords(t *testing.T) {
	for name, tc := range map[string]struct {
		mutate func(f *pictureFixture)
		want   string
	}{
		"not drawn": {func(f *pictureFixture) {
			f.builder.pictureDraw = func(context.Context, surface.Chart) ([]byte, error) { return nil, errors.New("out of ink") }
		}, "drawing it: out of ink"},
		"not kept":   {func(f *pictureFixture) { f.rows.err = errors.New("the database is down") }, "keeping it"},
		"not queued": {func(f *pictureFixture) { f.sends.insertErr = errors.New("the database is down") }, "queuing it"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newPictureFixture(t)
			tc.mutate(f)
			if got, err := f.show(t, titledChart); err != nil || got != shownDone {
				t.Fatalf("show = %q, %v", got, err)
			}
			if len(f.store.replies) != 1 || len(f.kicked) != 0 {
				t.Errorf("words %d, kicked %v", len(f.store.replies), f.kicked)
			}
			if log := f.log.String(); !strings.Contains(log, "a chart's picture was not sent") || !strings.Contains(log, tc.want) ||
				strings.Count(log, "level=WARN") != 1 {
				t.Errorf("log %q, want %q once", log, tc.want)
			}
		})
	}
}

// A file reply not written (the channel can no longer be posted to) is not
// kicked.
func TestAPictureNotQueuedIsNotKicked(t *testing.T) {
	f := newPictureFixture(t)
	f.sends.inserted = 0
	if _, err := f.show(t, titledChart); err != nil {
		t.Fatal(err)
	}
	if len(f.kicked) != 0 || f.log.Len() != 0 {
		t.Errorf("kicked %v, log %q", f.kicked, f.log)
	}
}

// Only a run posting to a channel whose chat shows pictures sends one, and only
// with somewhere to keep it; the dashboard draws the chart itself.
func TestOnlyAChatThatShowsPicturesIsSentOne(t *testing.T) {
	for name, mutate := range map[string]func(f *pictureFixture){
		"the dashboard":                func(f *pictureFixture) { f.store.reach = toDashboard },
		"a conversation on its stream": func(f *pictureFixture) { f.sends.reach.Streamed = true },
		"a channel not postable":       func(f *pictureFixture) { f.sends.reach.Postable = false },
		"a run not posting":            func(f *pictureFixture) { f.run.ReplyToChannel = false },
		"a provider sending no files": func(f *pictureFixture) {
			f.builder.sends.MaxFile = func(string) int64 { return 0 }
		},
		"nowhere to keep it":                     func(f *pictureFixture) { f.builder.files = nil },
		"a channel whose chat shows no pictures": func(f *pictureFixture) { f.sends.reach.Provider = "custom" },
		"no word of which chats show pictures":   func(f *pictureFixture) { f.builder.sends.Pictures = nil },
	} {
		t.Run(name, func(t *testing.T) {
			f := newPictureFixture(t)
			mutate(f)
			if _, err := f.show(t, titledChart); err != nil {
				t.Fatal(err)
			}
			if len(f.rows.rows) != 0 || f.sends.written() != 0 {
				t.Errorf("kept %d, file replies %d; want no picture", len(f.rows.rows), f.sends.written())
			}
		})
	}
}

// Where the files can go not being read sends the chart's words alone, and
// says so in the log, rather than failing the run's build.
func TestAFileReachNotReadSendsTheWordsAlone(t *testing.T) {
	f := newPictureFixture(t)
	f.sends.reachErr = errors.New("the database is down")
	if got, err := f.show(t, titledChart); err != nil || got != shownDone {
		t.Fatalf("show = %q, %v", got, err)
	}
	if len(f.rows.rows) != 0 || f.sends.written() != 0 || len(f.store.replies) != 1 {
		t.Errorf("kept %d, file replies %d, words %d", len(f.rows.rows), f.sends.written(), len(f.store.replies))
	}
	if log := f.log.String(); !strings.Contains(log, "as words alone") || !strings.Contains(log, "the database is down") {
		t.Errorf("log %q", log)
	}
}

// A run given both send_file and show reads where its conversation's files
// go once, not once a tool.
func TestABuildReadsWhereFilesGoOnce(t *testing.T) {
	f := newPictureFixture(t)
	f.fixture.store.attached = []db.Attachment{{ID: uuid.New(), SessionID: f.run.SessionID, Filename: "a.pdf"}}
	f.builder.note = func(context.Context, uuid.UUID, string, string, any) error { return nil }
	built := f.build(t)
	for _, name := range []string{SendFileToolName, ShowToolName} {
		tool(t, built, name)
	}
	if n := f.sends.reachReads.Load(); n != 1 {
		t.Errorf("read where the files go %d times, want once", n)
	}
}

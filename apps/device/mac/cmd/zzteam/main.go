// zzteam is a team's server for a trial: it links this Mac, and says back what it is told.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

type team struct {
	mu   sync.Mutex
	news chan struct{}
	chat []stream.Envelope
	runs int
	over map[string]bool
}

func (s *team) put(run string, e stream.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.chat = append(s.chat, stream.Envelope{Seq: int64(len(s.chat) + 1), At: time.Now(), RunID: run, Event: e})
	if _, is := e.(stream.RunFinished); is {
		s.over[run] = true
	}
	close(s.news)
	s.news = make(chan struct{})
}

func (s *team) stream(w http.ResponseWriter, r *http.Request, after int64, run string) {
	w.Header().Set("Content-Type", "text/event-stream")
	write := func(env stream.Envelope) {
		kind, data, err := stream.Encode(env)
		if err != nil {
			panic(err)
		}
		_, _ = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", env.Seq, kind, data)
		_ = http.NewResponseController(w).Flush()
	}
	write(stream.Envelope{Seq: after, At: time.Now(), Event: stream.Custom{Name: "at_work", Value: []byte(`{"runs":[]}`)}})
	for {
		s.mu.Lock()
		news, more, done := s.news, append([]stream.Envelope(nil), s.chat[min(after, int64(len(s.chat))):]...), run != "" && s.over[run]
		s.mu.Unlock()
		for _, env := range more {
			write(env)
			after = env.Seq
		}
		if done {
			write(stream.Envelope{Seq: after, At: time.Now(), Event: stream.Custom{Name: "over"}})
			return
		}
		select {
		case <-news:
		case <-r.Context().Done():
			return
		}
	}
}

func main() {
	at := os.Args[1]
	if err := keys.Save(keys.Link{Server: "http://" + at, Team: "Acme", Device: "Trial", Key: "oad_key"}); err != nil {
		panic(err)
	}
	s := &team{news: make(chan struct{}), over: map[string]bool{}}
	http.HandleFunc("GET /device", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"id":"d1","name":"Trial","person":"Dana","team":{"name":"Acme"},"bots":[{"agent":"Max","word":null},{"agent":"Coder","word":"Coder"}]}`)
	})
	http.HandleFunc("GET /device/events", func(w http.ResponseWriter, r *http.Request) {
		after, err := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
		if err != nil {
			s.mu.Lock()
			after = int64(len(s.chat))
			s.mu.Unlock()
		}
		s.stream(w, r, after, "")
	})
	http.HandleFunc("POST /device/say", func(w http.ResponseWriter, r *http.Request) {
		var a agents.Words
		_ = json.NewDecoder(r.Body).Decode(&a)
		fmt.Printf("SAID %.3f %s\n", float64(time.Now().UnixMilli())/1000, a.Text)
		s.mu.Lock()
		s.runs++
		run, after := fmt.Sprintf("r%d", s.runs), int64(len(s.chat))
		s.mu.Unlock()
		s.put("", stream.Custom{Name: agents.Delivered, Value: []byte(`{"message_id":"` + run + `m","to":[{"agent":"Max","bot_id":"b1","run_id":"` + run + `"}]}`)})
		s.put(run, stream.RunStarted{Agent: "Max"})
		go func() {
			time.Sleep(300 * time.Millisecond)
			answer := "I am on it."
			if strings.Contains(strings.ToLower(a.Text), "what is new") {
				answer = "Priya asks about Friday, and whether the small room is still free. She needs to know by noon, as somebody else wants to book it as well. And Sam sent the drawings that you wanted to see before the meeting."
			}
			for word := range strings.SplitSeq(answer, " ") {
				s.put(run, stream.TextMessageChunk{MessageID: run, Delta: word + " "})
				time.Sleep(20 * time.Millisecond)
			}
			s.put(run, stream.RunFinished{Status: stream.StatusSucceeded})
		}()
		s.stream(w, r, after, run)
	})
	http.HandleFunc("POST /device/stop", func(http.ResponseWriter, *http.Request) { fmt.Println("STOP") })
	http.HandleFunc("DELETE /device", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	fmt.Println("ready")
	panic(http.ListenAndServe(at, nil)) //nolint:gosec // a trial
}

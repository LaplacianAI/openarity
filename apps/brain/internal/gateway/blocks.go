package gateway

import (
	"strconv"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/brain/internal/approval"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

// promptBlocks is an approval as blocks: a header, the agent's words, and
// for each request its footer line and its call's arguments as fields. Nil
// for a prompt stored before its words were kept apart (Said), which is
// sent as its text.
func promptBlocks(p *approval.Prompt, now time.Time) []surface.Block {
	return layPrompt(p, func(r approval.PromptRequest) string { return approval.RequestLine(r, now) })
}

// settledPrompt is a prompt a tap settled, redrawn. Where each request
// stands is known: one over is its outcome, one still waiting its line as it
// was asked, code and time left. Where it is not (a notice written before
// it was kept), the whole prompt is over, with the outcome under it: each
// request named by its tool alone.
func settledPrompt(p *approval.Prompt, standing map[string]string, now time.Time) []surface.Block {
	if standing == nil {
		return layPrompt(p, func(r approval.PromptRequest) string { return approval.ToolName(r.Tool) })
	}
	return layPrompt(p, func(r approval.PromptRequest) string {
		if said, ok := standing[r.ID]; ok {
			return said
		}
		return approval.RequestLine(r, now)
	})
}

// standingPrompt is the prompt with only the requests still waiting asked,
// so a platform draws buttons for those alone. Where each stands is not
// known, none is asked: the whole prompt is settled.
func standingPrompt(p *approval.Prompt, standing map[string]string) *approval.Prompt {
	out := *p
	out.Requests = make([]approval.PromptRequest, len(p.Requests))
	for i, r := range p.Requests {
		if _, over := standing[r.ID]; over || standing == nil {
			r.Ask = false
		}
		out.Requests[i] = r
	}
	return &out
}

func layPrompt(p *approval.Prompt, line func(approval.PromptRequest) string) []surface.Block {
	if p == nil || p.Said == "" || len(p.Requests) == 0 {
		return nil
	}
	out := []surface.Block{
		{Kind: surface.BlockHeader, Text: promptHeader(p.Requests)},
		{Kind: surface.BlockText, Text: p.Said},
	}
	for _, r := range p.Requests {
		out = append(out, surface.Block{Kind: surface.BlockContext, Text: line(r)})
		if fields := summaryFields(r.Summary); len(fields) > 0 {
			out = append(out, surface.Block{Kind: surface.BlockFields, Fields: fields})
		}
	}
	return out
}

// promptHeader names what a prompt asks: the call, for one its person
// answers here, or how many wait.
func promptHeader(reqs []approval.PromptRequest) string {
	if len(reqs) > 1 {
		return strconv.Itoa(len(reqs)) + " calls wait for approval"
	}
	if r := reqs[0]; r.Ask {
		return "Approve " + approval.ToolName(r.Tool) + "?"
	}
	return approval.ToolName(reqs[0].Tool) + " waits for an approver"
}

// summaryFields is a call's summary as fields: "command: 253 characters" is
// a label and its value; a line with no label is a value alone.
func summaryFields(summary string) []surface.Field {
	var fields []surface.Field
	for _, l := range approval.SummaryLines(summary) {
		label, value, ok := strings.Cut(l, ": ")
		if !ok {
			label, value = "", l
		}
		fields = append(fields, surface.Field{Label: label, Value: value})
	}
	return fields
}

// saidBlocks is a delegate's words as blocks: its name on a line of its own,
// then its words, the name Text starts them with taken off. Nil for the run
// answering, whose words are Text alone.
func saidBlocks(by, text string) []surface.Block {
	name, words := surface.SplitSaid(by, text)
	if name == "" {
		return nil
	}
	return []surface.Block{
		{Kind: surface.BlockContext, Text: name},
		{Kind: surface.BlockText, Text: words},
	}
}

// Package openaicompat talks to anything speaking the OpenAI chat completions
// API: a LiteLLM proxy, an OmniRoute gateway, a provider directly.
//
// It is the only package in this module with a third-party dependency, and that
// is the point — agent.ModelClient is what keeps openai-go's types out of the
// pattern, the Spec and the brain.
package openaicompat

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/ssestream"
	"github.com/openai/openai-go/v3/shared"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// Client is safe for concurrent use.
type Client struct{ oai openai.Client }

// New points a client at a base URL ending in /v1.
//
// The gateway is a deployment choice rather than a code path: LiteLLM,
// OmniRoute and the providers themselves all answer the same endpoint, so there
// is nothing here to switch on.
func New(baseURL, apiKey string, opts ...option.RequestOption) *Client {
	all := append([]option.RequestOption{
		option.WithBaseURL(baseURL),
		option.WithAPIKey(apiKey),
	}, opts...)
	return &Client{oai: openai.NewClient(all...)}
}

func (c *Client) Complete(ctx context.Context, req agent.Request) (agent.Response, error) {
	params, err := toParams(req)
	if err != nil {
		return agent.Response{}, err
	}

	completion, err := c.oai.Chat.Completions.New(ctx, params)
	if refusedChoice(req, err) {
		completion, err = c.oai.Chat.Completions.New(ctx, unforced(params))
	}
	if err != nil {
		return agent.Response{}, modelError(err)
	}

	return fromCompletion(*completion, req.Model.Name)
}

// chooses is whether a request says which tool the model calls, or that it
// calls none.
func chooses(req agent.Request) bool {
	return req.MustCall != "" || req.NoCalls && len(req.Tools) > 0
}

// refusedChoice is a request that chose for the model, refused as a bad
// request: Claude will not be told which tool to call while it thinks, and
// some models never. Asked again without it, the model may still call the
// tool, or one it was to leave, and the pattern reads whatever comes back.
func refusedChoice(req agent.Request, err error) bool {
	var answered *openai.Error
	return chooses(req) && errors.As(err, &answered) && answered.StatusCode == http.StatusBadRequest
}

func unforced(params openai.ChatCompletionNewParams) openai.ChatCompletionNewParams {
	params.ToolChoice = openai.ChatCompletionToolChoiceOptionUnionParam{}
	return params
}

func (c *Client) Stream(ctx context.Context, req agent.Request) (agent.Stream, error) {
	params, err := toParams(req)
	if err != nil {
		return nil, err
	}

	// Without this the final chunk carries no usage, and every run reports zero
	// tokens — which looks like a free model rather than a missing field.
	params.StreamOptions = openai.ChatCompletionStreamOptionsParam{
		IncludeUsage: openai.Bool(true),
	}

	s := &stream{raw: c.oai.Chat.Completions.NewStreaming(ctx, params), model: req.Model.Name}
	if chooses(req) {
		s.unforced = func() *ssestream.Stream[openai.ChatCompletionChunk] {
			return c.oai.Chat.Completions.NewStreaming(ctx, unforced(params))
		}
		s.req = req
	}
	return s, nil
}

// stream turns chunks into text deltas and one final response.
//
// Tool calls arrive as fragments — the name in one chunk, the arguments JSON
// split across many more — and nothing can be dispatched until the last one
// lands. The accumulator does that reassembly, which is why this package exists
// rather than the pattern parsing SSE itself.
type stream struct {
	raw *ssestream.Stream[openai.ChatCompletionChunk]
	acc openai.ChatCompletionAccumulator

	// Tracked from the chunks alongside the accumulator rather than trusting
	// it alone. The accumulator discards what it holds when a chunk's id
	// changes mid-stream, and a gateway that renumbers — some do, between the
	// content and the trailing usage chunk — would otherwise hand back an
	// empty answer, no tokens, and no sign anything went wrong.
	text     strings.Builder
	thoughts thoughts
	usage    agent.Usage
	finish   string
	calls    []fragment

	// model is the one asked, which the turn's reasoning is kept against.
	model string

	// unforced asks again without naming the tool, once, for a stream
	// refused before its first chunk because it named one; req is what was
	// asked, to tell that refusal from any other.
	unforced func() *ssestream.Stream[openai.ChatCompletionChunk]
	req      agent.Request
	seen     bool

	cur  agent.StreamEvent
	err  error
	done bool
}

func (s *stream) Next() bool {
	if s.done {
		return false
	}

	for s.next() {
		chunk := s.raw.Current()
		s.seen = true
		s.acc.AddChunk(chunk)
		reasoning := s.observe(chunk)

		// Chunks carrying only tool-call fragments or usage produce no delta.
		// Skipping them rather than emitting empty events keeps a consumer from
		// having to filter.
		var text string
		if len(chunk.Choices) > 0 {
			text = chunk.Choices[0].Delta.Content
		}
		if text != "" || reasoning != "" {
			s.cur = agent.StreamEvent{Text: text, Reasoning: reasoning}
			return true
		}
	}

	if err := s.raw.Err(); err != nil {
		s.err = modelError(err)
		return false
	}

	// An error here is not always fatal. The accumulator having nothing usable
	// matters only if the chunks had nothing either; when they carried an
	// answer, that answer is what the caller is owed, and repair rebuilds it
	// from the zero response fromCompletion returned.
	final, err := fromCompletion(s.acc.ChatCompletion, s.model)
	if err != nil && s.text.Len() == 0 && s.finish == "" {
		s.err = err
		return false
	}
	s.repair(&final)

	// A turn that ends on tool_calls and carries none is a contradiction, and
	// the one outcome worth ruling out: silently, it is a successful run whose
	// answer announces work that never happened.
	if final.Finish == agent.FinishToolCalls && len(final.Message.ToolCalls) == 0 {
		s.err = fmt.Errorf("the turn ended on %q and carried no tool calls: %w",
			s.finish, agent.ErrIncompleteStream)
		return false
	}

	s.cur = agent.StreamEvent{Final: &final}
	s.done = true
	return true
}

// observe records what each chunk carried, so nothing depends on the
// accumulator still holding it at the end, and returns the reasoning it can
// show. The accumulator keeps no reasoning at all: it is in no field openai-go
// declares.
func (s *stream) observe(chunk openai.ChatCompletionChunk) string {
	if u := usageOf(chunk.Usage); u != (agent.Usage{}) {
		s.usage = u
	}
	if len(chunk.Choices) == 0 {
		return ""
	}

	choice := chunk.Choices[0]
	s.text.WriteString(choice.Delta.Content)
	s.collect(choice.Delta.ToolCalls)
	if choice.FinishReason != "" {
		s.finish = choice.FinishReason
	}
	extras := choice.Delta.JSON.ExtraFields
	return s.thoughts.add(extra(extras, fieldContent), extra(extras, fieldPlain), extra(extras, fieldDetails))
}

// A fragment is one tool call being assembled from the pieces it arrives in.
// Name and arguments are appended rather than assigned: a gateway may split
// either across chunks, and arguments almost always are.
type fragment struct {
	id, name, args string
}

// collect keeps the tool-call pieces as they pass, so losing the accumulator
// does not lose the calls with it. An index identifies a call within a turn;
// the id, when it comes, identifies it to the provider.
func (s *stream) collect(deltas []openai.ChatCompletionChunkChoiceDeltaToolCall) {
	for _, delta := range deltas {
		at := int(delta.Index)
		if at < 0 {
			continue
		}
		for len(s.calls) <= at {
			s.calls = append(s.calls, fragment{})
		}

		if delta.ID != "" {
			s.calls[at].id = delta.ID
		}
		s.calls[at].name += delta.Function.Name
		s.calls[at].args += delta.Function.Arguments
	}
}

// assembled is what passed through the chunks, as tool calls. A fragment with
// no name is dropped: an index that only ever carried argument text is not a
// call anyone can dispatch, and passing it on turns a stream problem into a
// confusing tool-not-found further away.
func (s *stream) assembled() []agent.ToolCall {
	out := make([]agent.ToolCall, 0, len(s.calls))
	for _, f := range s.calls {
		if f.name == "" {
			continue
		}
		out = append(out, agent.ToolCall{
			ID: f.id, Name: f.name, Arguments: argumentsOf(f.args),
		})
	}
	return out
}

// argumentsOf is a call's arguments as JSON, wherever a call crosses this
// API: from a completion, from a stream, and back out in a replayed turn. A
// tool that takes none is called with no argument text at all by some models
// behind this API (Anthropic's, through a compatible gateway), which is an
// empty object, not invalid JSON. A stream cut off cleanly after a call's
// name, with no finish reason and no argument text, reads the same way; a
// cut that leaves part of the text is still refused as not JSON.
func argumentsOf(s string) json.RawMessage {
	if strings.TrimSpace(s) == "" {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(s)
}

// repair replaces whatever the accumulator lost. What was tracked here is
// preferred rather than used as a fallback: the accumulator can come back with
// part of an answer as easily as none of it, and half a reply is worse than an
// empty one because nothing about it looks wrong.
//
// The accumulator is still what assembles tool calls, whose arguments arrive
// as fragments that mean nothing until they are whole.
func (s *stream) repair(final *agent.Response) {
	final.Message.Role = agent.RoleAssistant
	if s.text.Len() > 0 {
		final.Message.Content = []agent.Content{{Type: agent.ContentText, Text: s.text.String()}}
	}
	if r := s.thoughts.reasoning(s.model); r != nil {
		final.Message.Reasoning = r
	}
	if s.usage != (agent.Usage{}) {
		final.Usage = s.usage
	}
	// Defence rather than a fixed bug: the accumulator was measured to keep the
	// finish reason across an id change even though it loses the text and the
	// usage. Kept because the chunks are authoritative and it costs nothing,
	// and because losing it is the worst of the three — no reason at all
	// converts to FinishStop, so a turn truncated at MaxTokens would read as a
	// turn that finished, and the loop would dispatch its half-written call.
	if s.finish != "" {
		final.Finish = finishReason(s.finish)
	}
	// Tool calls were left to the accumulator alone until a real gateway was
	// measured dropping them roughly once in ten streamed turns — the same
	// renumbering that costs the text, but far worse: a pattern reads no tool
	// calls as a finished turn and hands back the model's preamble as the
	// answer, with no error anywhere.
	if len(s.calls) > 0 {
		final.Message.ToolCalls = s.assembled()
	}
}

// next is the raw stream's next chunk, after asking once more without the
// named tool if the first answer refused it.
func (s *stream) next() bool {
	if s.raw.Next() {
		return true
	}
	if s.seen || s.unforced == nil || !refusedChoice(s.req, s.raw.Err()) {
		return false
	}
	_ = s.raw.Close()
	s.raw, s.unforced = s.unforced(), nil
	return s.raw.Next()
}

func (s *stream) Event() agent.StreamEvent { return s.cur }
func (s *stream) Err() error               { return s.err }
func (s *stream) Close() error             { return s.raw.Close() }

func toParams(req agent.Request) (openai.ChatCompletionNewParams, error) {
	params := openai.ChatCompletionNewParams{Model: req.Model.Name}

	if req.Model.MaxTokens > 0 {
		params.MaxCompletionTokens = openai.Int(int64(req.Model.MaxTokens))
	}
	if req.Model.Temperature != nil {
		params.Temperature = openai.Float(*req.Model.Temperature)
	}

	msgs := make([]openai.ChatCompletionMessageParamUnion, 0, len(req.Messages)+1)
	if len(req.System) > 0 {
		parts, err := textParts(req.System)
		if err != nil {
			return params, err
		}
		msgs = append(msgs, openai.SystemMessage(parts))
	}

	for i, m := range req.Messages {
		converted, err := toMessage(m, req.Model.Name)
		if err != nil {
			return params, fmt.Errorf("message %d: %w", i, err)
		}
		msgs = append(msgs, converted)
	}
	params.Messages = msgs

	tools, err := toTools(req.Tools)
	if err != nil {
		return params, err
	}
	params.Tools = tools
	switch {
	case req.MustCall != "":
		params.ToolChoice = openai.ToolChoiceOptionFunctionToolChoice(
			openai.ChatCompletionNamedToolChoiceFunctionParam{Name: req.MustCall})
	case chooses(req):
		params.ToolChoice = openai.ChatCompletionToolChoiceOptionUnionParam{OfAuto: openai.String("none")}
	}

	if format, ok := toResponseFormat(req.OutputSchema); ok {
		params.ResponseFormat = format
	}

	return params, nil
}

// textParts converts blocks that must be text — the system prompt and tool
// results. A blob in either is a caller mistake worth naming rather than
// dropping.
func textParts(blocks []agent.Content) ([]openai.ChatCompletionContentPartTextParam, error) {
	parts := make([]openai.ChatCompletionContentPartTextParam, 0, len(blocks))
	for _, b := range blocks {
		if b.Type != agent.ContentText {
			return nil, fmt.Errorf("a %s block cannot be sent here; only text can", b.Type)
		}
		part := openai.ChatCompletionContentPartTextParam{Text: b.Text}
		if b.Cacheable {
			markCacheable(&part)
		}
		parts = append(parts, part)
	}
	return parts, nil
}

// markCacheable attaches Anthropic's cache_control to a content part.
//
// There is no field for it in the OpenAI schema; a gateway forwarding to
// Anthropic reads it off the part as an extra key. Providers that do not
// understand it ignore it, so this is safe to send everywhere.
func markCacheable(part *openai.ChatCompletionContentPartTextParam) {
	part.SetExtraFields(map[string]any{
		"cache_control": map[string]string{"type": "ephemeral"},
	})
}

// toMessage converts one message for the named model, which decides whether
// an assistant turn's reasoning goes with it.
func toMessage(m agent.Message, model string) (openai.ChatCompletionMessageParamUnion, error) {
	switch m.Role {
	case agent.RoleSystem:
		parts, err := textParts(m.Content)
		if err != nil {
			return openai.ChatCompletionMessageParamUnion{}, err
		}
		return openai.SystemMessage(parts), nil

	case agent.RoleUser:
		parts, err := userParts(m.Content)
		if err != nil {
			return openai.ChatCompletionMessageParamUnion{}, err
		}
		return openai.UserMessage(parts), nil

	case agent.RoleTool:
		parts, err := textParts(m.Content)
		if err != nil {
			return openai.ChatCompletionMessageParamUnion{}, err
		}
		return openai.ToolMessage(parts, m.ToolCallID), nil

	case agent.RoleAssistant:
		return toAssistant(m, model)

	default:
		return openai.ChatCompletionMessageParamUnion{}, fmt.Errorf("unknown role %q", m.Role)
	}
}

// toAssistant rebuilds a turn the model produced, tool calls included. Replaying
// them matters: a tool result whose call is missing from the history is rejected
// by the provider rather than ignored. So does its reasoning, to the model
// that wrote it: DeepSeek refuses a request with tools that leaves it out.
func toAssistant(m agent.Message, model string) (openai.ChatCompletionMessageParamUnion, error) {
	msg := openai.ChatCompletionAssistantMessageParam{}
	if extras := toExtras(m.Reasoning, model); extras != nil {
		msg.SetExtraFields(extras)
	}

	if text := m.Text(); text != "" {
		msg.Content.OfString = openai.String(text)
	}

	for _, call := range m.ToolCalls {
		msg.ToolCalls = append(msg.ToolCalls, openai.ChatCompletionMessageToolCallUnionParam{
			OfFunction: &openai.ChatCompletionMessageFunctionToolCallParam{
				ID: call.ID,
				Function: openai.ChatCompletionMessageFunctionToolCallFunctionParam{
					Name:      call.Name,
					Arguments: string(argumentsOf(string(call.Arguments))),
				},
			},
		})
	}

	return openai.ChatCompletionMessageParamUnion{OfAssistant: &msg}, nil
}

func userParts(blocks []agent.Content) ([]openai.ChatCompletionContentPartUnionParam, error) {
	parts := make([]openai.ChatCompletionContentPartUnionParam, 0, len(blocks))

	for _, b := range blocks {
		switch b.Type {
		case agent.ContentText:
			text := openai.ChatCompletionContentPartTextParam{Text: b.Text}
			if b.Cacheable {
				markCacheable(&text)
			}
			parts = append(parts, openai.ChatCompletionContentPartUnionParam{OfText: &text})

		case agent.ContentImage:
			if b.Blob == nil {
				return nil, fmt.Errorf("an image block carried no blob")
			}
			if err := loaded(b.Blob); err != nil {
				return nil, err
			}
			parts = append(parts, openai.ChatCompletionContentPartUnionParam{
				OfImageURL: &openai.ChatCompletionContentPartImageParam{
					ImageURL: openai.ChatCompletionContentPartImageImageURLParam{URL: dataURI(b.Blob)},
				},
			})

		case agent.ContentFile:
			if b.Blob == nil {
				return nil, fmt.Errorf("a file block carried no blob")
			}
			if err := loaded(b.Blob); err != nil {
				return nil, err
			}
			parts = append(parts, openai.ChatCompletionContentPartUnionParam{
				OfFile: &openai.ChatCompletionContentPartFileParam{
					File: openai.ChatCompletionContentPartFileFileParam{
						FileData: openai.String(dataURI(b.Blob)),
						Filename: openai.String(b.Blob.Name),
					},
				},
			})

		default:
			return nil, fmt.Errorf("unknown content type %q", b.Type)
		}
	}

	return parts, nil
}

// loaded refuses a blob with no bytes: one whose Ref was never resolved, sent
// as it is, would reach the model as an empty file and say nothing about why.
func loaded(b *agent.Blob) error {
	if len(b.Data) > 0 {
		return nil
	}
	if b.Ref != "" {
		return fmt.Errorf("the file %q (%s) was never loaded: fill its Data before the request", b.Name, b.Ref)
	}
	return fmt.Errorf("the file %q has no bytes", b.Name)
}

// dataURI is how bytes reach a provider that only accepts addresses. Base64
// inflates by 4/3, so a 5 MB photo travels as roughly 6.7 MB — the size cap
// belongs where the attachment is admitted, not here.
func dataURI(b *agent.Blob) string {
	return "data:" + b.MediaType + ";base64," + base64.StdEncoding.EncodeToString(b.Data)
}

func toTools(tools []agent.Tool) ([]openai.ChatCompletionToolUnionParam, error) {
	if len(tools) == 0 {
		return nil, nil
	}

	out := make([]openai.ChatCompletionToolUnionParam, 0, len(tools))
	for _, t := range tools {
		def := shared.FunctionDefinitionParam{Name: t.Name}
		if t.Description != "" {
			def.Description = openai.String(t.Description)
		}

		// Decoded rather than passed through: the field is a map on the wire,
		// and a schema that is not an object would otherwise be rejected by the
		// provider with an error naming neither the tool nor the reason.
		if len(t.Schema) > 0 {
			var schema map[string]any
			if err := json.Unmarshal(t.Schema, &schema); err != nil {
				return nil, fmt.Errorf("tool %q has an unparsable schema: %w", t.Name, err)
			}
			def.Parameters = schema
		}

		out = append(out, openai.ChatCompletionFunctionTool(def))
	}
	return out, nil
}

func fromCompletion(c openai.ChatCompletion, model string) (agent.Response, error) {
	if len(c.Choices) == 0 {
		return agent.Response{}, fmt.Errorf("the response carried no choices")
	}
	choice := c.Choices[0]

	msg := agent.Message{Role: agent.RoleAssistant}
	if choice.Message.Content != "" {
		msg.Content = []agent.Content{{Type: agent.ContentText, Text: choice.Message.Content}}
	}
	var t thoughts
	extras := choice.Message.JSON.ExtraFields
	t.add(extra(extras, fieldContent), extra(extras, fieldPlain), extra(extras, fieldDetails))
	msg.Reasoning = t.reasoning(model)

	for _, call := range choice.Message.ToolCalls {
		msg.ToolCalls = append(msg.ToolCalls, agent.ToolCall{
			ID:        call.ID,
			Name:      call.Function.Name,
			Arguments: argumentsOf(call.Function.Arguments),
		})
	}

	return agent.Response{
		Message: msg,
		Finish:  finishReason(choice.FinishReason),
		Usage:   usageOf(c.Usage),
	}, nil
}

// finishReason maps the wire's vocabulary onto ours.
//
// An unrecognised value becomes FinishStop rather than an error: gateways
// invent reasons, and refusing a completed turn over a label we have not seen
// throws away an answer the model actually produced.
func finishReason(reason string) agent.FinishReason {
	switch reason {
	case "tool_calls", "function_call":
		return agent.FinishToolCalls
	case "length", "max_tokens":
		return agent.FinishLength
	case "content_filter":
		return agent.FinishFilter
	default:
		return agent.FinishStop
	}
}

func toResponseFormat(out *agent.OutputSchema) (openai.ChatCompletionNewParamsResponseFormatUnion, bool) {
	if out == nil {
		return openai.ChatCompletionNewParamsResponseFormatUnion{}, false
	}

	var schema any
	if err := json.Unmarshal(out.JSON, &schema); err != nil {
		return openai.ChatCompletionNewParamsResponseFormatUnion{}, false
	}

	format := shared.ResponseFormatJSONSchemaJSONSchemaParam{
		Name:   out.Name,
		Schema: schema,
	}
	if out.Description != "" {
		format.Description = openai.String(out.Description)
	}
	if out.Strict {
		format.Strict = openai.Bool(true)
	}

	return openai.ChatCompletionNewParamsResponseFormatUnion{
		OfJSONSchema: &shared.ResponseFormatJSONSchemaParam{JSONSchema: format},
	}, true
}

func modelError(err error) error {
	var answered *openai.Error
	if errors.As(err, &answered) {
		return &agent.ModelError{Status: answered.StatusCode, Code: answered.Code, RetryAfter: retryAfter(answered.Response)}
	}
	return err
}

// longestRetryAfter bounds a wait a response asks for, so a number too
// large for a Duration is never converted.
const longestRetryAfter = 24 * time.Hour

// retryAfter is how long a response asked to be left: Retry-After-Ms, or
// Retry-After in seconds or as a date, as openai-go reads them; 0 for none,
// for a time already past, or for nonsense; never more than a day. A
// Retry-After-Ms that says nothing usable leaves it to Retry-After. The
// brain's watchers read Retry-After for a page they poll
// (triggers.retryAfterOf), a different header's use with its own bounds.
func retryAfter(res *http.Response) time.Duration {
	if res == nil {
		return 0
	}
	within := func(d float64) time.Duration {
		if d <= 0 || math.IsNaN(d) {
			return 0
		}
		return time.Duration(min(d, float64(longestRetryAfter)))
	}
	if ms, err := strconv.ParseFloat(res.Header.Get("Retry-After-Ms"), 64); err == nil {
		if d := within(ms * float64(time.Millisecond)); d > 0 {
			return d
		}
	}
	v := res.Header.Get("Retry-After")
	if s, err := strconv.ParseFloat(v, 64); err == nil {
		return within(s * float64(time.Second))
	}
	if at, err := http.ParseTime(v); err == nil {
		return within(float64(time.Until(at)))
	}
	return 0
}

// the compiler is what keeps this honest: the pattern only ever sees the
// interface, so a signature drifting here is a build failure rather than a
// runtime surprise.
var _ agent.ModelClient = (*Client)(nil)

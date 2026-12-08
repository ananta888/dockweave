package credentialbroker

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ananta888/dockweave/internal/credentialvault"
)

// OpenAI-compatible frontend for Anthropic's Messages API. A provider with
// OpenAICompat=true accepts /v1/chat/completions (OpenAI format) and the broker
// translates it to /v1/messages (Anthropic) and back, so OpenAI-compatible
// harnesses (OpenCode) can drive an Anthropic subscription. Supports text,
// function calling (tool_use) and images (base64 data URLs); audio/video and
// arbitrary URLs are not translated.

// ---- request types ----

// openAIChatRequest is the OpenAI /v1/chat/completions request.
type openAIChatRequest struct {
	Model       string          `json:"model"`
	Messages    []openAIMessage `json:"messages"`
	Tools       []openAITool    `json:"tools,omitempty"`
	Temperature *float64        `json:"temperature,omitempty"`
	MaxTokens   int             `json:"max_tokens,omitempty"`
	Stream      bool            `json:"stream,omitempty"`
}

// openAIMessage mirrors the OpenAI message. Content is string or an array of
// parts; assistant messages may carry tool_calls, tool messages a tool_call_id.
type openAIMessage struct {
	Role       string           `json:"role"`
	Content    json.RawMessage  `json:"content"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
}

type openAITool struct {
	Type     string         `json:"type"` // "function"
	Function openAIFunction `json:"function"`
}

type openAIFunction struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

type openAIToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"` // "function"
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"` // JSON string
	} `json:"function"`
}

// openAIContentPart is one part of an array-valued OpenAI content.
type openAIContentPart struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	ImageURL struct {
		URL string `json:"url"`
	} `json:"image_url"`
}

// ---- anthropic types ----

// anthropicRequest is the Anthropic /v1/messages request.
type anthropicRequest struct {
	Model       string             `json:"model"`
	Messages    []anthropicMessage `json:"messages"`
	System      string             `json:"system,omitempty"`
	Tools       []anthropicTool    `json:"tools,omitempty"`
	MaxTokens   int                `json:"max_tokens"`
	Temperature *float64           `json:"temperature,omitempty"`
	Stream      bool               `json:"stream,omitempty"`
}

type anthropicMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"` // string | array of blocks
}

type anthropicTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
}

// anthropicBlock is one block of an array-valued Anthropic content.
type anthropicBlock struct {
	Type   string          `json:"type"`
	Text   string          `json:"text"`
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	Input  json.RawMessage `json:"input"`
	Source *struct {
		Type      string `json:"type"`
		MediaType string `json:"media_type"`
		Data      string `json:"data"`
	} `json:"source"`
}

const defaultMaxTokens = 4096

// toAnthropic translates an OpenAI chat request to an Anthropic messages
// request, including tools and multimodal content.
func toAnthropic(req *openAIChatRequest) (*anthropicRequest, error) {
	if req.Model == "" {
		return nil, errors.New("model is required")
	}
	out := &anthropicRequest{
		Model:       req.Model,
		MaxTokens:   req.MaxTokens,
		Temperature: req.Temperature,
		Stream:      req.Stream,
	}
	if out.MaxTokens <= 0 {
		out.MaxTokens = defaultMaxTokens
	}
	for _, t := range req.Tools {
		if t.Type != "" && t.Type != "function" {
			continue
		}
		out.Tools = append(out.Tools, anthropicTool{
			Name:        t.Function.Name,
			Description: t.Function.Description,
			InputSchema: t.Function.Parameters,
		})
	}
	var system []string
	for _, m := range req.Messages {
		switch m.Role {
		case "system":
			if s := contentText(m.Content); s != "" {
				system = append(system, s)
			}
		case "user":
			c, err := userContentToAnthropic(m.Content)
			if err != nil {
				return nil, err
			}
			out.Messages = append(out.Messages, anthropicMessage{Role: "user", Content: c})
		case "assistant":
			out.Messages = append(out.Messages, anthropicMessage{Role: "assistant", Content: assistantToAnthropic(m)})
		case "tool":
			out.Messages = append(out.Messages, anthropicMessage{Role: "user", Content: toolResultToAnthropic(m)})
		}
	}
	out.System = strings.Join(system, "\n\n")
	return out, nil
}

// contentText extracts the plain text of a string-valued (or text-only
// array-valued) content.
func contentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []openAIContentPart
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	var b strings.Builder
	for _, p := range parts {
		if p.Type == "text" || p.Type == "input_text" || p.Text != "" {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

// imageSource parses a base64 data URL into its media type and payload.
func imageSource(url string) (mediaType, data string, ok bool) {
	const prefix = "data:"
	if !strings.HasPrefix(url, prefix) {
		return "", "", false
	}
	rest := url[len(prefix):]
	comma := strings.IndexByte(rest, ',')
	if comma < 0 {
		return "", "", false
	}
	mt := rest[:comma]
	if i := strings.IndexByte(mt, ';'); i >= 0 {
		mt = mt[:i]
	}
	payload := rest[comma+1:]
	if mt == "" || payload == "" {
		return "", "", false
	}
	return mt, payload, true
}

// userContentToAnthropic converts OpenAI user content (string or parts with
// text/images) to Anthropic content (string or blocks).
func userContentToAnthropic(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 {
		return json.RawMessage(`""`), nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return raw, nil // string content passes through
	}
	var parts []openAIContentPart
	if json.Unmarshal(raw, &parts) != nil {
		return nil, errors.New("invalid message content")
	}
	blocks := make([]map[string]any, 0, len(parts))
	for _, p := range parts {
		switch {
		case p.Text != "" || p.Type == "text" || p.Type == "input_text":
			blocks = append(blocks, map[string]any{"type": "text", "text": p.Text})
		case p.ImageURL.URL != "" || p.Type == "image_url" || p.Type == "input_image":
			mt, data, ok := imageSource(p.ImageURL.URL)
			if !ok {
				continue // skip non-base64 images (not supported)
			}
			blocks = append(blocks, map[string]any{"type": "image", "source": map[string]any{
				"type": "base64", "media_type": mt, "data": data,
			}})
		}
	}
	b, err := json.Marshal(blocks)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(b), nil
}

// assistantToAnthropic converts an OpenAI assistant message (text + tool_calls)
// to Anthropic content blocks (text + tool_use).
func assistantToAnthropic(m openAIMessage) json.RawMessage {
	text := contentText(m.Content)
	if len(m.ToolCalls) == 0 {
		b, _ := json.Marshal(text)
		return json.RawMessage(b)
	}
	var blocks []map[string]any
	if text != "" {
		blocks = append(blocks, map[string]any{"type": "text", "text": text})
	}
	for _, tc := range m.ToolCalls {
		var input any
		_ = json.Unmarshal([]byte(tc.Function.Arguments), &input)
		blocks = append(blocks, map[string]any{
			"type": "tool_use", "id": tc.ID, "name": tc.Function.Name, "input": input,
		})
	}
	b, _ := json.Marshal(blocks)
	return json.RawMessage(b)
}

// toolResultToAnthropic converts an OpenAI tool message to an Anthropic
// tool_result block (inside a user message).
func toolResultToAnthropic(m openAIMessage) json.RawMessage {
	block := map[string]any{
		"type": "tool_result", "tool_use_id": m.ToolCallID, "content": contentText(m.Content),
	}
	b, _ := json.Marshal([]map[string]any{block})
	return json.RawMessage(b)
}

// ---- response types ----

// anthropicResponse is the Anthropic /v1/messages response.
type anthropicResponse struct {
	Content    []anthropicBlock `json:"content"`
	StopReason string           `json:"stop_reason"`
	Usage      anthropicUsage   `json:"usage"`
}

type anthropicUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

// openAIChatResponse is the OpenAI chat completion response.
type openAIChatResponse struct {
	ID      string         `json:"id"`
	Object  string         `json:"object"`
	Model   string         `json:"model"`
	Choices []openAIChoice `json:"choices"`
	Usage   openAIUsage    `json:"usage"`
}

type openAIChoice struct {
	Index        int           `json:"index"`
	Message      openAIMessage `json:"message"`
	FinishReason string        `json:"finish_reason"`
}

type openAIUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

func mapStopReason(s string) string {
	switch s {
	case "end_turn", "stop_sequence":
		return "stop"
	case "max_tokens":
		return "length"
	case "tool_use":
		return "tool_calls"
	default:
		return "stop"
	}
}

// fromAnthropic translates an Anthropic response back to an OpenAI response,
// including tool_use blocks.
func fromAnthropic(model string, resp *anthropicResponse) *openAIChatResponse {
	var text strings.Builder
	var toolCalls []openAIToolCall
	for _, b := range resp.Content {
		switch b.Type {
		case "text":
			text.WriteString(b.Text)
		case "tool_use":
			args := string(b.Input)
			if len(b.Input) > 0 && args == "" {
				args = "{}"
			}
			tc := openAIToolCall{ID: b.ID, Type: "function"}
			tc.Function.Name = b.Name
			tc.Function.Arguments = args
			toolCalls = append(toolCalls, tc)
		}
	}
	msg := openAIMessage{Role: "assistant", Content: json.RawMessage(mustJSONString(text.String())), ToolCalls: toolCalls}
	out := &openAIChatResponse{
		ID:     "chatcmpl-" + model,
		Object: "chat.completion",
		Model:  model,
		Choices: []openAIChoice{{
			Index:        0,
			Message:      msg,
			FinishReason: mapStopReason(resp.StopReason),
		}},
		Usage: openAIUsage{
			PromptTokens:     resp.Usage.InputTokens,
			CompletionTokens: resp.Usage.OutputTokens,
			TotalTokens:      resp.Usage.InputTokens + resp.Usage.OutputTokens,
		},
	}
	return out
}

func mustJSONString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// ---- streaming ----

// anthropicStreamEvent is one SSE event from Anthropic's stream.
type anthropicStreamEvent struct {
	Type  string `json:"type"`
	Index int    `json:"index"`
	Delta struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta"`
	ContentBlock struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"content_block"`
}

// writeOpenAIChunk writes one OpenAI SSE chunk.
func writeOpenAIChunk(w http.ResponseWriter, model string, delta openAIMessage, finish string) {
	chunk := map[string]any{
		"id": "chatcmpl-" + model, "object": "chat.completion.chunk", "model": model,
		"choices": []map[string]any{{
			"index": 0, "delta": delta, "finish_reason": finishOrNil(finish),
		}},
	}
	b, _ := json.Marshal(chunk)
	_, _ = w.Write([]byte("data: " + string(b) + "\n\n"))
}

func finishOrNil(finish string) any {
	if finish == "" {
		return nil
	}
	return finish
}

// writeOpenAIToolChunk writes an OpenAI chunk carrying a tool_calls delta.
func writeOpenAIToolChunk(w http.ResponseWriter, model string, index int, tc map[string]any, finish string) {
	chunk := map[string]any{
		"id": "chatcmpl-" + model, "object": "chat.completion.chunk", "model": model,
		"choices": []map[string]any{{
			"index": 0, "delta": map[string]any{"tool_calls": []map[string]any{tc}},
			"finish_reason": finishOrNil(finish),
		}},
	}
	b, _ := json.Marshal(chunk)
	_, _ = w.Write([]byte("data: " + string(b) + "\n\n"))
}

// translateAnthropicStream reads an Anthropic SSE stream and writes the
// equivalent OpenAI SSE stream (text and tool_use deltas) to w.
func translateAnthropicStream(w http.ResponseWriter, body io.Reader, model string) (string, error) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	writeOpenAIChunk(w, model, openAIMessage{Role: "assistant"}, "")
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}

	stop := "stop"
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" {
			continue
		}
		var ev anthropicStreamEvent
		if err := json.Unmarshal([]byte(payload), &ev); err != nil {
			continue
		}
		switch ev.Type {
		case "content_block_start":
			if ev.ContentBlock.Type == "tool_use" {
				writeOpenAIToolChunk(w, model, ev.Index, map[string]any{
					"index": ev.Index, "id": ev.ContentBlock.ID, "type": "function",
					"function": map[string]any{"name": ev.ContentBlock.Name, "arguments": ""},
				}, "")
			}
		case "content_block_delta":
			switch ev.Delta.Type {
			case "text_delta":
				if ev.Delta.Text != "" {
					writeOpenAIChunk(w, model, openAIMessage{Content: json.RawMessage(mustJSONString(ev.Delta.Text))}, "")
				}
			case "input_json_delta":
				if ev.Delta.PartialJSON != "" {
					writeOpenAIToolChunk(w, model, ev.Index, map[string]any{
						"index": ev.Index, "type": "function",
						"function": map[string]any{"arguments": ev.Delta.PartialJSON},
					}, "")
				}
			}
		case "message_delta":
			if ev.Delta.StopReason != "" {
				stop = mapStopReason(ev.Delta.StopReason)
			}
		}
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}
	writeOpenAIChunk(w, model, openAIMessage{}, stop)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	_, _ = w.Write([]byte("data: [DONE]\n\n"))
	return stop, sc.Err()
}

// serveOpenAICompat handles one OpenAI chat completion against an
// OpenAICompat provider: translate to Anthropic Messages, forward, translate
// the response back, and settle the budget reservation and request log.
func (s *Server) serveOpenAICompat(w http.ResponseWriter, r *http.Request, provider Provider, secret credentialvault.Secret, body []byte, grant Grant, res *Reservation, committed *bool, start time.Time, model string, entry *RequestLogEntry) {
	fail := func(status int, msg string) {
		entry.Status = status
		s.record(*entry)
		writeError(w, status, msg)
	}

	var req openAIChatRequest
	if err := json.Unmarshal(body, &req); err != nil {
		fail(http.StatusBadRequest, "invalid OpenAI request")
		return
	}
	anthropic, err := toAnthropic(&req)
	if err != nil {
		fail(http.StatusBadRequest, err.Error())
		return
	}
	anthropicBody, _ := json.Marshal(anthropic)
	target := strings.TrimRight(provider.BaseURL, "/") + "/v1/messages"
	outReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, target, bytes.NewReader(anthropicBody))
	if err != nil {
		fail(http.StatusBadRequest, "invalid upstream request")
		return
	}
	outReq.Header.Set("Content-Type", "application/json")
	outReq.Header.Set("Accept", "application/json")
	if err := s.injectCredential(r.Context(), outReq, provider, secret); err != nil {
		fail(http.StatusBadGateway, "credential refresh failed")
		return
	}

	resp, err := s.client.Do(outReq)
	if err != nil {
		fail(http.StatusBadGateway, "upstream request failed")
		return
	}
	defer resp.Body.Close()

	var prompt, completion int64
	if req.Stream {
		if resp.StatusCode >= 300 {
			entry.Status = resp.StatusCode
			s.record(*entry)
			w.WriteHeader(resp.StatusCode)
			_, _ = io.Copy(w, io.LimitReader(resp.Body, 1<<20))
			return
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = translateAnthropicStream(w, resp.Body, req.Model)
		prompt, completion = estimateTokens(anthropicBody)
	} else {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		if resp.StatusCode >= 300 {
			entry.Status = resp.StatusCode
			s.record(*entry)
			w.WriteHeader(resp.StatusCode)
			_, _ = w.Write(raw)
			return
		}
		var ar anthropicResponse
		if err := json.Unmarshal(raw, &ar); err != nil {
			fail(http.StatusBadGateway, "invalid Anthropic response")
			return
		}
		prompt = int64(ar.Usage.InputTokens)
		completion = int64(ar.Usage.OutputTokens)
		writeJSON(w, http.StatusOK, fromAnthropic(req.Model, &ar))
	}

	res.Commit(prompt, completion, grant)
	*committed = true
	entry.Status = resp.StatusCode
	entry.PromptTokens = prompt
	entry.CompletionTokens = completion
	entry.DurationMS = time.Since(start).Milliseconds()
	s.record(*entry)
}

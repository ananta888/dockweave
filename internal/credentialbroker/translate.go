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
// harnesses (OpenCode) can drive an Anthropic subscription. Text-only for now:
// tool calls and multimodal content are not translated.

// openAIChatRequest is the OpenAI /v1/chat/completions request.
type openAIChatRequest struct {
	Model       string          `json:"model"`
	Messages    []openAIMessage `json:"messages"`
	Temperature *float64        `json:"temperature,omitempty"`
	MaxTokens   int             `json:"max_tokens,omitempty"`
	Stream      bool            `json:"stream,omitempty"`
}

type openAIMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// anthropicRequest is the Anthropic /v1/messages request.
type anthropicRequest struct {
	Model       string             `json:"model"`
	Messages    []anthropicMessage `json:"messages"`
	System      string             `json:"system,omitempty"`
	MaxTokens   int                `json:"max_tokens"`
	Temperature *float64           `json:"temperature,omitempty"`
	Stream      bool               `json:"stream,omitempty"`
}

type anthropicMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

const defaultMaxTokens = 4096

// toAnthropic translates an OpenAI chat request to an Anthropic messages
// request. System messages become the top-level system prompt; other roles
// pass through. Anthropic requires max_tokens, so a missing value gets a
// default.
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
	var system []string
	for _, m := range req.Messages {
		switch m.Role {
		case "system":
			system = append(system, m.Content)
		case "user", "assistant":
			out.Messages = append(out.Messages, anthropicMessage(m))
		}
	}
	out.System = strings.Join(system, "\n\n")
	return out, nil
}

// anthropicResponse is the Anthropic /v1/messages response.
type anthropicResponse struct {
	Content    []anthropicContent `json:"content"`
	StopReason string             `json:"stop_reason"`
	Usage      anthropicUsage     `json:"usage"`
}

type anthropicContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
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

// fromAnthropic translates an Anthropic response back to an OpenAI response.
func fromAnthropic(model string, resp *anthropicResponse) *openAIChatResponse {
	var b strings.Builder
	for _, c := range resp.Content {
		if c.Type == "text" {
			b.WriteString(c.Text)
		}
	}
	out := &openAIChatResponse{
		ID:     "chatcmpl-" + model,
		Object: "chat.completion",
		Model:  model,
		Choices: []openAIChoice{{
			Index:        0,
			Message:      openAIMessage{Role: "assistant", Content: b.String()},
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

// ---- streaming ----

// anthropicStreamEvent is one SSE event from Anthropic's stream.
type anthropicStreamEvent struct {
	Type  string `json:"type"`
	Delta struct {
		Type       string `json:"type"`
		Text       string `json:"text"`
		StopReason string `json:"stop_reason"`
	} `json:"delta"`
	ContentBlock struct {
		Type string `json:"type"`
	} `json:"content_block"`
}

// writeOpenAIStreamStart writes the first OpenAI SSE chunk (role).
func writeOpenAIStreamStart(w http.ResponseWriter, model string) {
	writeOpenAIChunk(w, model, openAIMessage{Role: "assistant"}, "")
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

// translateAnthropicStream reads an Anthropic SSE stream and writes the
// equivalent OpenAI SSE stream to w. It returns the final stop reason.
func translateAnthropicStream(w http.ResponseWriter, body io.Reader, model string) (string, error) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	writeOpenAIStreamStart(w, model)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}

	stop := "stop"
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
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
		case "content_block_delta":
			if ev.Delta.Type == "text_delta" && ev.Delta.Text != "" {
				writeOpenAIChunk(w, model, openAIMessage{Content: ev.Delta.Text}, "")
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
			}
		case "message_delta":
			if ev.Delta.StopReason != "" {
				stop = mapStopReason(ev.Delta.StopReason)
			}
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
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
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

package credentialbroker

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestToAnthropicExtractsSystem(t *testing.T) {
	req := &openAIChatRequest{
		Model: "claude-sonnet-4-5",
		Messages: []openAIMessage{
			{Role: "system", Content: "Sei präzise."},
			{Role: "user", Content: "Hallo"},
			{Role: "assistant", Content: "Hi"},
		},
	}
	out, err := toAnthropic(req)
	if err != nil {
		t.Fatal(err)
	}
	if out.System != "Sei präzise." {
		t.Fatalf("system = %q", out.System)
	}
	if len(out.Messages) != 2 || out.Messages[0].Role != "user" || out.Messages[1].Role != "assistant" {
		t.Fatalf("messages = %+v", out.Messages)
	}
	if out.MaxTokens != defaultMaxTokens {
		t.Fatalf("max_tokens = %d, want default %d", out.MaxTokens, defaultMaxTokens)
	}
	if out.Model != "claude-sonnet-4-5" {
		t.Fatalf("model = %q", out.Model)
	}
}

func TestToAnthropicRequiresModel(t *testing.T) {
	if _, err := toAnthropic(&openAIChatRequest{}); err == nil {
		t.Fatal("expected error for empty model")
	}
}

func TestFromAnthropicConcatenatesContent(t *testing.T) {
	resp := &anthropicResponse{
		Content:    []anthropicContent{{Type: "text", Text: "Hello"}, {Type: "text", Text: " world"}},
		StopReason: "end_turn",
		Usage:      anthropicUsage{InputTokens: 10, OutputTokens: 5},
	}
	out := fromAnthropic("claude-sonnet-4-5", resp)
	if out.Choices[0].Message.Content != "Hello world" {
		t.Fatalf("content = %q", out.Choices[0].Message.Content)
	}
	if out.Choices[0].FinishReason != "stop" {
		t.Fatalf("finish = %q", out.Choices[0].FinishReason)
	}
	if out.Usage.PromptTokens != 10 || out.Usage.CompletionTokens != 5 || out.Usage.TotalTokens != 15 {
		t.Fatalf("usage = %+v", out.Usage)
	}
	if out.Object != "chat.completion" {
		t.Fatalf("object = %q", out.Object)
	}
}

func TestMapStopReason(t *testing.T) {
	cases := map[string]string{
		"end_turn": "stop", "stop_sequence": "stop", "max_tokens": "length", "tool_use": "tool_calls",
	}
	for in, want := range cases {
		if got := mapStopReason(in); got != want {
			t.Errorf("mapStopReason(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTranslateAnthropicStream(t *testing.T) {
	// Anthropic SSE stream.
	stream := "event: content_block_delta\n" +
		"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hello\"}}\n\n" +
		"event: content_block_delta\n" +
		"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\" world\"}}\n\n" +
		"event: message_delta\n" +
		"data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n" +
		"event: message_stop\n" +
		"data: {\"type\":\"message_stop\"}\n\n"

	rec := httptest.NewRecorder()
	stop, err := translateAnthropicStream(rec, strings.NewReader(stream), "claude-sonnet-4-5")
	if err != nil {
		t.Fatal(err)
	}
	if stop != "stop" {
		t.Fatalf("stop = %q", stop)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "data: [DONE]") {
		t.Fatalf("missing [DONE]: %s", body)
	}
	// Collect the delta content across chunks.
	var chunks []map[string]any
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data: ") || strings.Contains(line, "[DONE]") {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &m); err == nil {
			chunks = append(chunks, m)
		}
	}
	var text strings.Builder
	for _, c := range chunks {
		choices, _ := c["choices"].([]any)
		for _, ch := range choices {
			cm, _ := ch.(map[string]any)
			d, _ := cm["delta"].(map[string]any)
			if s, ok := d["content"].(string); ok {
				text.WriteString(s)
			}
		}
	}
	if text.String() != "Hello world" {
		t.Fatalf("streamed text = %q", text.String())
	}
}

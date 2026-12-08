package credentialbroker

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func str(s string) json.RawMessage { return json.RawMessage(mustJSONString(s)) }

func TestToAnthropicExtractsSystem(t *testing.T) {
	req := &openAIChatRequest{
		Model: "claude-sonnet-4-5",
		Messages: []openAIMessage{
			{Role: "system", Content: str("Sei präzise.")},
			{Role: "user", Content: str("Hallo")},
			{Role: "assistant", Content: str("Hi")},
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
}

func TestToAnthropicRequiresModel(t *testing.T) {
	if _, err := toAnthropic(&openAIChatRequest{}); err == nil {
		t.Fatal("expected error for empty model")
	}
}

func TestToAnthropicTools(t *testing.T) {
	req := &openAIChatRequest{
		Model: "claude-sonnet-4-5",
		Tools: []openAITool{{Type: "function", Function: openAIFunction{
			Name: "get_weather", Description: "Holt das Wetter",
			Parameters: map[string]any{"type": "object", "properties": map[string]any{"city": map[string]any{"type": "string"}}},
		}}},
		Messages: []openAIMessage{
			{Role: "user", Content: str("Wie ist das Wetter in Paris?")},
			{Role: "assistant", Content: json.RawMessage("null"), ToolCalls: []openAIToolCall{{
				ID: "call_1", Type: "function",
				Function: struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				}{Name: "get_weather", Arguments: `{"city":"Paris"}`},
			}}},
			{Role: "tool", ToolCallID: "call_1", Content: str("sonnig, 20°C")},
		},
	}
	out, err := toAnthropic(req)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Tools) != 1 || out.Tools[0].Name != "get_weather" || out.Tools[0].InputSchema["type"] != "object" {
		t.Fatalf("tools = %+v", out.Tools)
	}
	if len(out.Messages) != 3 {
		t.Fatalf("messages = %d, want 3", len(out.Messages))
	}
	// assistant -> tool_use block
	var asst []anthropicBlock
	_ = json.Unmarshal(out.Messages[1].Content, &asst)
	if len(asst) != 1 || asst[0].Type != "tool_use" || asst[0].Name != "get_weather" {
		t.Fatalf("assistant content = %+v", asst)
	}
	// tool -> tool_result block in a user message
	var tool []anthropicBlock
	_ = json.Unmarshal(out.Messages[2].Content, &tool)
	if out.Messages[2].Role != "user" || len(tool) != 1 || tool[0].Type != "tool_result" {
		t.Fatalf("tool content = %+v (role %s)", tool, out.Messages[2].Role)
	}
}

func TestToAnthropicImage(t *testing.T) {
	req := &openAIChatRequest{
		Model: "claude-sonnet-4-5",
		Messages: []openAIMessage{{Role: "user", Content: json.RawMessage(`[
			{"type":"text","text":"Was siehst du?"},
			{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}
		]`)}},
	}
	out, err := toAnthropic(req)
	if err != nil {
		t.Fatal(err)
	}
	var blocks []anthropicBlock
	if err := json.Unmarshal(out.Messages[0].Content, &blocks); err != nil {
		t.Fatalf("content not array: %s", out.Messages[0].Content)
	}
	if len(blocks) != 2 || blocks[0].Type != "text" || blocks[1].Type != "image" {
		t.Fatalf("blocks = %+v", blocks)
	}
	if blocks[1].Source == nil || blocks[1].Source.MediaType != "image/png" || blocks[1].Source.Data != "AAAA" {
		t.Fatalf("image source = %+v", blocks[1].Source)
	}
}

func TestFromAnthropicConcatenatesContent(t *testing.T) {
	resp := &anthropicResponse{
		Content:    []anthropicBlock{{Type: "text", Text: "Hello"}, {Type: "text", Text: " world"}},
		StopReason: "end_turn",
		Usage:      anthropicUsage{InputTokens: 10, OutputTokens: 5},
	}
	out := fromAnthropic("claude-sonnet-4-5", resp)
	if contentText(out.Choices[0].Message.Content) != "Hello world" {
		t.Fatalf("content = %q", contentText(out.Choices[0].Message.Content))
	}
	if out.Choices[0].FinishReason != "stop" {
		t.Fatalf("finish = %q", out.Choices[0].FinishReason)
	}
	if out.Usage.PromptTokens != 10 || out.Usage.CompletionTokens != 5 || out.Usage.TotalTokens != 15 {
		t.Fatalf("usage = %+v", out.Usage)
	}
}

func TestFromAnthropicToolUse(t *testing.T) {
	resp := &anthropicResponse{
		Content:    []anthropicBlock{{Type: "tool_use", ID: "toolu_1", Name: "get_weather", Input: json.RawMessage(`{"city":"Paris"}`)}},
		StopReason: "tool_use",
		Usage:      anthropicUsage{InputTokens: 10, OutputTokens: 5},
	}
	out := fromAnthropic("claude-sonnet-4-5", resp)
	tc := out.Choices[0].Message.ToolCalls
	if len(tc) != 1 || tc[0].ID != "toolu_1" || tc[0].Function.Name != "get_weather" || tc[0].Function.Arguments != `{"city":"Paris"}` {
		t.Fatalf("tool_calls = %+v", tc)
	}
	if out.Choices[0].FinishReason != "tool_calls" {
		t.Fatalf("finish = %q", out.Choices[0].FinishReason)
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
	var text strings.Builder
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data: ") || strings.Contains(line, "[DONE]") {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &m); err != nil {
			continue
		}
		for _, ch := range m["choices"].([]any) {
			cm := ch.(map[string]any)
			if d, ok := cm["delta"].(map[string]any); ok {
				if s, ok := d["content"].(string); ok {
					text.WriteString(s)
				}
			}
		}
	}
	if text.String() != "Hello world" {
		t.Fatalf("streamed text = %q", text.String())
	}
}

func TestTranslateAnthropicStreamToolUse(t *testing.T) {
	stream := "event: content_block_start\n" +
		"data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"get_weather\"}}\n\n" +
		"event: content_block_delta\n" +
		"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"city\\\":\\\"Paris\\\"}\"}}\n\n" +
		"event: message_delta\n" +
		"data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"}}\n\n"

	rec := httptest.NewRecorder()
	stop, err := translateAnthropicStream(rec, strings.NewReader(stream), "claude-sonnet-4-5")
	if err != nil {
		t.Fatal(err)
	}
	if stop != "tool_calls" {
		t.Fatalf("stop = %q", stop)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "get_weather") || !strings.Contains(body, "Paris") {
		t.Fatalf("missing tool_use in stream: %s", body)
	}
}

package api

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ananta888/dockweave/internal/agentsession"
)

type fakeSessions struct {
	out string
	err error
	got string
}

func (f *fakeSessions) Prompt(ctx context.Context, idOrName, prompt string) (string, error) {
	f.got = prompt
	return f.out, f.err
}

func (f *fakeSessions) Close(string) {}

func TestStreamAgent(t *testing.T) {
	fs := &fakeSessions{out: "Hallo Welt"}
	s := &Server{Sessions: fs}
	req := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	rec := httptest.NewRecorder()

	s.streamAgent(rec, req, "chatcmpl-x", 1, "demo", "opencode", "", "ag_1", "hi", "", "")

	body := rec.Body.String()
	for _, want := range []string{
		`"object":"chat.completion.chunk"`,
		`"role":"assistant"`,
		`"content":"Hallo Welt"`,
		`"finish_reason":"stop"`,
		"data: [DONE]",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("stream body missing %q\n%s", want, body)
		}
	}
	if fs.got != "hi" {
		t.Errorf("prompt = %q, want hi", fs.got)
	}
}

func TestStreamAgentError(t *testing.T) {
	fs := &fakeSessions{err: agentsession.ErrNoResponse}
	s := &Server{Sessions: fs}
	rec := httptest.NewRecorder()
	s.streamAgent(rec, httptest.NewRequest("POST", "/v1/chat/completions", nil), "id", 1, "m", "opencode", "", "a", "hi", "", "")

	body := rec.Body.String()
	if !strings.Contains(body, "agent_error") || !strings.Contains(body, "data: [DONE]") {
		t.Errorf("error stream body = %q", body)
	}
}

func TestOpenAIFailMapping(t *testing.T) {
	cases := []struct {
		err  error
		want int
		code string
	}{
		{agentsession.ErrNoResponse, 502, "agent_no_response"},
		{agentsession.ErrSessionClosed, 502, "agent_session_closed"},
		{context.DeadlineExceeded, 504, "timeout"},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		(&Server{}).openAIFail(rec, c.err)
		if rec.Code != c.want {
			t.Errorf("%v: status %d, want %d", c.err, rec.Code, c.want)
		}
		if !strings.Contains(rec.Body.String(), c.code) {
			t.Errorf("%v: body %q missing %q", c.err, rec.Body.String(), c.code)
		}
	}
}

var _ = errors.Is

func TestConversationKey(t *testing.T) {
	cases := []struct {
		req  openAIChatReq
		hdr  string
		want string
	}{
		{openAIChatReq{SessionID: "s-1"}, "", "s-1"},
		{openAIChatReq{}, "ISS-7", "ISS-7"},
		{openAIChatReq{}, "", "default"},
		{openAIChatReq{SessionID: "s-2"}, "ISS-8", "s-2"}, // session_id wins
	}
	for _, c := range cases {
		r := httptest.NewRequest("POST", "/", nil)
		if c.hdr != "" {
			r.Header.Set(issueHeader, c.hdr)
		}
		if got := conversationKey(c.req, r); got != c.want {
			t.Errorf("conversationKey(%+v, %q) = %q, want %q", c.req, c.hdr, got, c.want)
		}
	}
}

func TestFormatMessages(t *testing.T) {
	msgs := []openAIMessage{
		{Role: "system", Content: "be concise"},
		{Role: "user", Content: "hi"},
		{Role: "assistant", Content: "hello"},
	}
	got := formatMessages(msgs)
	for _, want := range []string{"System: be concise", "User: hi", "Assistant: hello"} {
		if !strings.Contains(got, want) {
			t.Errorf("formatMessages missing %q:\n%s", want, got)
		}
	}
}

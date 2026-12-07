package nativeagent

import (
	"errors"
	"testing"

	"github.com/ananta888/dockweave/internal/model"
)

func TestLastTaskComplete(t *testing.T) {
	out := `{"type":"event_msg","payload":{"type":"token_count"}}
{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"CODE"}}
{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"ANSWER"}}`
	if got, errMsg, ok := lastTaskComplete(out); !ok || got != "ANSWER" || errMsg != "" {
		t.Fatalf("got %q err=%q ok=%v", got, errMsg, ok)
	}
}

func TestClaudeAssistantText(t *testing.T) {
	out := `{"type":"assistant","message":{"role":"assistant","content":[{"type":"thinking","text":"hmm"},{"type":"text","text":"Hallo"}]}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use"}]}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Welt"}]}}`
	if got := claudeAssistantText(out); got != "Hallo\nWelt" {
		t.Fatalf("got %q", got)
	}
}

func TestThreadIDFromPath(t *testing.T) {
	m := threadIDRe.FindStringSubmatch("/x/rollout-2026-11-13T12-47-43-01a1d4f3-1599-7f23-bf37-5f1be3961c54.jsonl")
	if len(m) != 2 || m[1] != "01a1d4f3-1599-7f23-bf37-5f1be3961c54" {
		t.Fatalf("match = %v", m)
	}
}

func TestResumeArg(t *testing.T) {
	cases := []struct {
		cont        model.Continuity
		sessionName string
		want        string
	}{
		{model.ContinuityDaemon, "", ""},
		{model.ContinuityPassthrough, "", ""},
		{"", "", "latest"},
		{model.ContinuityHarness, "", "latest"},
		{model.ContinuityNamed, "dw-7", "dw-7"},
	}
	for _, c := range cases {
		if got := resumeArg(c.cont, c.sessionName); got != c.want {
			t.Errorf("resumeArg(%q, %q) = %q, want %q", c.cont, c.sessionName, got, c.want)
		}
	}
}

// answerOpenCode must reject a malformed resume token before touching Docker,
// so a stale/foreign token fails closed instead of answering the wrong form.
func TestAnswerOpenCodeRejectsBadResume(t *testing.T) {
	m := &Manager{} // no Docker; must not be reached
	for _, resume := range []string{"", "not-json", `{"formID":""}`, `{}`} {
		if _, err := m.answerOpenCode(t.Context(), "agent", resume, "answer"); err == nil {
			t.Errorf("answerOpenCode(%q) = nil error, want ErrInvalidResume", resume)
		} else if !errors.Is(err, ErrInvalidResume) {
			t.Errorf("answerOpenCode(%q) = %v, want ErrInvalidResume", resume, err)
		}
	}
}

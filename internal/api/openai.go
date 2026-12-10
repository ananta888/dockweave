// OpenAI-compatible endpoint: exposes running DockWeave agents as models.
//
//	GET  /v1/models               → agent list as OpenAI models
//	POST /v1/chat/completions     → drive one agent, OpenAI-format response
//
// The endpoint reuses the agent's live terminal session (agentsession), so a
// prompt sent through the API is also visible in the DockWeave web terminal /
// TUI and the session stays manually usable.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ananta888/dockweave/internal/agentsession"
	"github.com/ananta888/dockweave/internal/model"
	"github.com/ananta888/dockweave/internal/nativeagent"
	"github.com/ananta888/dockweave/internal/persistence"
)

// openAIModels lists running agents as OpenAI models.
func (s *Server) openAIModels(w http.ResponseWriter, r *http.Request) {
	agents, err := s.Agents.List(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	data := make([]map[string]any, 0, len(agents))
	for _, a := range agents {
		if a.State != model.AgentRunning {
			continue // a stopped agent cannot be driven through its TTY
		}
		data = append(data, map[string]any{
			"id":       a.Name,
			"object":   "model",
			"created":  a.CreatedAt.Unix(),
			"owned_by": "dockweave",
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

type openAIChatReq struct {
	Model     string          `json:"model"`
	Messages  []openAIMessage `json:"messages"`
	Stream    bool            `json:"stream"`
	SessionID string          `json:"session_id,omitempty"`
}

type openAIMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// openAIChatCompletions drives one agent with the last user message and
// returns the response in OpenAI chat.completions shape.
// timeoutHeader lets a caller set the agent timeout of one request.
const (
	timeoutHeader   = "X-DockWeave-Timeout"
	minAgentTimeout = 10
	maxAgentTimeout = 3600
)

func (s *Server) openAIChatCompletions(w http.ResponseWriter, r *http.Request) {
	if s.Sessions == nil && s.Native == nil {
		writeErr(w, http.StatusNotImplemented, "not_implemented", errAgentSessionsUnavailable)
		return
	}
	var req openAIChatReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}
	if req.Model == "" {
		writeErr(w, http.StatusBadRequest, "invalid", errNoModel)
		return
	}
	// Resolve the model to an agent (name or id).
	agent, err := s.Agents.Get(r.Context(), req.Model)
	if err != nil {
		writeErr(w, http.StatusNotFound, "model_not_found", err)
		return
	}

	// Continuity: how the daemon supplies conversation context for this turn.
	// See model.Continuity. The prompt text and the harness resume directive
	// are derived from the mode and the conversation key.
	cont := agent.Continuity.OrDefault(model.DefaultContinuity(agent.Type, s.ChatContinuity))
	key := conversationKey(req, r)
	prompt, sessionName, err := s.assemblePrompt(r.Context(), cont, agent.ID, key, req.Messages)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}

	// Pipeline enforcement (ADR 0002): a downstream agent only takes work
	// while every incoming gate passed on the current workspace content.
	// This runs before the first byte reaches the agent (fail-closed).
	if !s.admitPipelineWork(w, r, agent) {
		return
	}

	// X-DockWeave-Timeout: how long the caller waits for the agent (seconds).
	// Slow local models need more than the default per turn.
	if sec, err := strconv.Atoi(strings.TrimSpace(r.Header.Get(timeoutHeader))); err == nil && sec >= minAgentTimeout && sec <= maxAgentTimeout {
		ctx, cancel := context.WithTimeout(r.Context(), time.Duration(sec)*time.Second)
		defer cancel()
		r = r.WithContext(ctx)
	}

	done := s.live.begin(model.LiveWork{Kind: model.LiveEndpointJob, AgentID: agent.ID,
		IssueID: strings.TrimSpace(r.Header.Get(issueHeader))})
	defer done()

	id := "chatcmpl-" + time.Now().UTC().Format("20060102150405.000000000")
	created := time.Now().Unix()

	if req.Stream {
		s.streamAgent(w, r, id, created, req.Model, agent.Type, string(agent.Runtime), agent.ID, prompt, cont, sessionName)
		return
	}

	content, err := s.promptAgentContinuity(r.Context(), agent.Type, string(agent.Runtime), agent.ID, prompt, cont, sessionName)
	if err != nil {
		s.openAIFail(w, err)
		return
	}
	s.recordTurn(r.Context(), cont, agent.ID, key, prompt, content)

	writeJSON(w, http.StatusOK, map[string]any{
		"id":      id,
		"object":  "chat.completion",
		"created": created,
		"model":   req.Model,
		"choices": []map[string]any{{
			"index":         0,
			"message":       map[string]string{"role": "assistant", "content": content},
			"finish_reason": "stop",
		}},
		"usage": map[string]int{"prompt_tokens": 0, "completion_tokens": 0, "total_tokens": 0},
	})
}

// streamAgent emits the captured response as an SSE stream. The capture itself
// is not incremental (the agent's TUI renders a whole turn), so the content is
// delivered as one delta when the turn completes, followed by a stop chunk.
// Keep-alive comments prevent proxies and clients from timing out while the
// agent is thinking.
func (s *Server) streamAgent(w http.ResponseWriter, r *http.Request, id string, created int64, model, agentType, agentRuntime, agentID, prompt string, cont model.Continuity, sessionName string) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "internal", errors.New("streaming unsupported by server"))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	writeData := func(v any) bool {
		b, err := json.Marshal(v)
		if err != nil {
			return false
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
			return false
		}
		fl.Flush()
		return true
	}
	chunk := func(delta map[string]any, finish any) map[string]any {
		return map[string]any{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   model,
			"choices": []map[string]any{{
				"index":         0,
				"delta":         delta,
				"finish_reason": finish,
			}},
		}
	}

	if !writeData(chunk(map[string]any{"role": "assistant"}, nil)) {
		return
	}

	type result struct {
		content string
		err     error
	}
	done := make(chan result, 1)
	ctx := r.Context()
	go func() {
		c, err := s.promptAgentContinuity(ctx, agentType, agentRuntime, agentID, prompt, cont, sessionName)
		done <- result{content: c, err: err}
	}()

	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}
			fl.Flush()
		case res := <-done:
			if res.err != nil {
				b, _ := json.Marshal(map[string]any{
					"error": map[string]string{"message": res.err.Error(), "type": "agent_error"},
				})
				_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
				_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
				fl.Flush()
				return
			}
			if !writeData(chunk(map[string]any{"content": res.content}, nil)) {
				return
			}
			if !writeData(chunk(map[string]any{}, "stop")) {
				return
			}
			_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
			fl.Flush()
			return
		}
	}
}

// promptAgent prefers the harness's native API and falls back to driving the
// live TUI. The fallback keeps codex/claude and older agents working. It
// keeps the harness's own session (harness continuity).
func (s *Server) promptAgent(ctx context.Context, agentType, agentRuntime, agentID, prompt string) (string, error) {
	return s.promptAgentContinuity(ctx, agentType, agentRuntime, agentID, prompt, "", "")
}

// promptAgentContinuity is promptAgent with an explicit continuity mode and,
// for "named" mode, the session name.
func (s *Server) promptAgentContinuity(ctx context.Context, agentType, agentRuntime, agentID, prompt string, cont model.Continuity, sessionName string) (string, error) {
	if s.Native != nil {
		out, err := s.Native.PromptContinuity(ctx, agentType, agentRuntime, agentID, prompt, cont, sessionName)
		if err == nil {
			return out, nil
		}
		if errors.Is(err, nativeagent.ErrAlreadySubmitted) {
			return "", err
		}
		// Unsupported or pre-submit failures fall back to the TUI driver.
	}
	if s.LocalPrompt != nil {
		if a, err := s.Agents.Get(ctx, agentID); err == nil && a.Backend == model.BackendLocal {
			return s.LocalPrompt(ctx, agentID, prompt)
		}
	}
	if s.Sessions == nil {
		return "", errAgentSessionsUnavailable
	}
	return s.Sessions.Prompt(ctx, agentID, prompt)
}

// promptAgentResult is promptAgent returning a structured Result: text, or a
// pending question. It mirrors promptAgentContinuity's fallback logic.
func (s *Server) promptAgentResult(ctx context.Context, agentType, agentRuntime, agentID, prompt string) (*nativeagent.Result, error) {
	if s.Native != nil {
		out, err := s.Native.PromptResultContinuity(ctx, agentType, agentRuntime, agentID, prompt, "", "")
		if err == nil {
			return out, nil
		}
		if errors.Is(err, nativeagent.ErrAlreadySubmitted) {
			return nil, err
		}
		// Unsupported or pre-submit failures fall back to the TUI driver.
	}
	if s.LocalPrompt != nil {
		if a, err := s.Agents.Get(ctx, agentID); err == nil && a.Backend == model.BackendLocal {
			txt, err := s.LocalPrompt(ctx, agentID, prompt)
			if err != nil {
				return nil, err
			}
			return &nativeagent.Result{Text: txt}, nil
		}
	}
	if s.Sessions == nil {
		return nil, errAgentSessionsUnavailable
	}
	txt, err := s.Sessions.Prompt(ctx, agentID, prompt)
	if err != nil {
		return nil, err
	}
	return &nativeagent.Result{Text: txt}, nil
}

// openAIFail maps agent-session failures to OpenAI-style HTTP errors.
func (s *Server) openAIFail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, agentsession.ErrNoResponse):
		writeErr(w, http.StatusBadGateway, "agent_no_response", err)
	case errors.Is(err, agentsession.ErrSessionClosed):
		writeErr(w, http.StatusBadGateway, "agent_session_closed", err)
	case errors.Is(err, context.DeadlineExceeded):
		writeErr(w, http.StatusGatewayTimeout, "timeout", err)
	default:
		s.fail(w, err)
	}
}

func lastUserMessage(msgs []openAIMessage) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "user" {
			return msgs[i].Content
		}
	}
	return ""
}

// conversationKey identifies the conversation a turn belongs to: the explicit
// session_id field, the issue header, or a per-agent "default" conversation.
func conversationKey(req openAIChatReq, r *http.Request) string {
	if k := strings.TrimSpace(req.SessionID); k != "" {
		return k
	}
	if k := strings.TrimSpace(r.Header.Get(issueHeader)); k != "" {
		return k
	}
	return "default"
}

// assemblePrompt builds the prompt text and, for "named" mode, the session
// name, from the continuity mode and the incoming messages.
func (s *Server) assemblePrompt(ctx context.Context, cont model.Continuity, agentID, key string, msgs []openAIMessage) (string, string, error) {
	last := lastUserMessage(msgs)
	if strings.TrimSpace(last) == "" {
		return "", "", errNoPrompt
	}
	switch cont {
	case model.ContinuityDaemon:
		history, err := s.Store.ChatHistory(ctx, agentID, key)
		if err != nil {
			return "", "", err
		}
		return formatHistory(history) + last, "", nil
	case model.ContinuityPassthrough:
		return formatMessages(msgs), "", nil
	case model.ContinuityNamed:
		return last, key, nil
	default: // harness
		return last, "", nil
	}
}

// recordTurn appends the completed turn to the rolling daemon context; only
// the daemon mode keeps a transcript.
func (s *Server) recordTurn(ctx context.Context, cont model.Continuity, agentID, key, prompt, answer string) {
	if cont != model.ContinuityDaemon {
		return
	}
	_ = s.Store.AppendChatTurn(ctx, agentID, key, persistence.ChatTurn{Role: "user", Content: prompt})
	_ = s.Store.AppendChatTurn(ctx, agentID, key, persistence.ChatTurn{Role: "assistant", Content: answer})
}

// formatHistory renders a rolling context as a compact transcript.
func formatHistory(history []persistence.ChatTurn) string {
	var b strings.Builder
	for _, t := range history {
		b.WriteString(roleLabel(t.Role))
		b.WriteString(": ")
		b.WriteString(t.Content)
		b.WriteString("\n")
	}
	return b.String()
}

// formatMessages renders the full request history as a transcript.
func formatMessages(msgs []openAIMessage) string {
	var b strings.Builder
	for _, m := range msgs {
		if strings.TrimSpace(m.Content) == "" {
			continue
		}
		b.WriteString(roleLabel(m.Role))
		b.WriteString(": ")
		b.WriteString(m.Content)
		b.WriteString("\n")
	}
	return b.String()
}

// roleLabel maps an OpenAI role to a short transcript label.
func roleLabel(role string) string {
	switch role {
	case "assistant":
		return "Assistant"
	case "system":
		return "System"
	default:
		return "User"
	}
}

// Errors for the OpenAI endpoint.
var (
	errAgentSessionsUnavailable = &staticError{"agent sessions are not configured on this daemon"}
	errNoModel                  = &staticError{"missing model (agent name)"}
	errNoPrompt                 = &staticError{"missing user message"}
)

type staticError struct{ msg string }

func (e *staticError) Error() string { return e.msg }

// AgentSessions is the subset of agentsession.Manager used by the OpenAI
// endpoint. Keeping it an interface makes the handlers testable.
type AgentSessions interface {
	Prompt(ctx context.Context, idOrName, prompt string) (string, error)
	// Close releases a cached session; it is a no-op if none exists.
	Close(idOrName string)
}

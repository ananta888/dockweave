// Package nativeagent talks to agent harnesses through their own structured
// interfaces (opencode server, codex app-server, …) instead of scraping the
// rendered TUI. The existing agentsession package remains the fallback.
package nativeagent

import (
	"context"
	"errors"
	"time"

	"github.com/ananta888/dockweave/internal/dockerclient"
	"github.com/ananta888/dockweave/internal/model"
)

// ErrUnsupported means the harness type has no native backend.
var ErrUnsupported = errors.New("native backend not supported for this agent type")

// ErrAlreadySubmitted means the prompt reached the agent but reading the
// structured response failed. Callers must not fall back to the TUI driver,
// otherwise the prompt would be submitted twice.
var ErrAlreadySubmitted = errors.New("prompt already submitted to the agent")

// ErrInvalidResume means a pending-question resume token cannot be used (it
// is malformed, or the harness session behind it no longer exists).
var ErrInvalidResume = errors.New("invalid pending-question resume token")

// Question is a pending question an agent asked during a turn. Instead of a
// text answer, the turn paused on a question (e.g. the OpenCode question
// tool); a human must answer it before the agent can continue.
type Question struct {
	Text    string   `json:"text"`
	Options []string `json:"options,omitempty"` // answer choices ("" = free text)
	// Resume is an opaque token that Answer needs to feed the answer back and
	// resume the turn. Its format is harness-specific.
	Resume string `json:"resume"`
}

// Result is the outcome of driving an agent for one turn: either text, or a
// pending question that requires a human answer.
type Result struct {
	Text     string    `json:"text,omitempty"`
	Question *Question `json:"question,omitempty"`
}

// Manager routes prompts to native harness backends.
type Manager struct {
	Docker        *dockerclient.Client
	FindContainer func(ctx context.Context, idOrName string) (string, error)
	Timeout       time.Duration
	// TypePrompt submits a prompt into the live TUI (used by the Claude
	// transcript adapter).
	TypePrompt func(ctx context.Context, idOrName, prompt string) error
	// PressEnter retries the submit if a TUI dropped the first Enter.
	PressEnter func(ctx context.Context, idOrName string) error
}

// New creates a Manager. Timeout defaults to 3 minutes.
func New(docker *dockerclient.Client, find func(ctx context.Context, idOrName string) (string, error)) *Manager {
	return &Manager{Docker: docker, FindContainer: find, Timeout: 3 * time.Minute}
}

// timeout is how long a prompt may take: the caller's deadline when it set one
// (e.g. a slow local model with a longer per-role timeout), else m.Timeout.
func (m *Manager) timeout(ctx context.Context) time.Duration {
	if d, ok := ctx.Deadline(); ok {
		if rem := time.Until(d); rem > 0 {
			return rem
		}
	}
	return m.Timeout
}

// Prompt sends a prompt through the harness's native API. It returns
// ErrUnsupported for harness types without an adapter; callers should fall
// back to the TUI session driver in that case. Continuity defaults to
// "harness" (the harness's own session).
func (m *Manager) Prompt(ctx context.Context, agentType, runtime, idOrName, prompt string) (string, error) {
	return m.PromptContinuity(ctx, agentType, runtime, idOrName, prompt, "", "")
}

// PromptContinuity is Prompt with an explicit chat continuity mode and,
// for "named" mode, the session name. Sessionful harnesses (opencode, codex,
// claude) always resume their own pinned session/thread and ignore cont.
func (m *Manager) PromptContinuity(ctx context.Context, agentType, runtime, idOrName, prompt string, cont model.Continuity, sessionName string) (string, error) {
	r, err := m.PromptResultContinuity(ctx, agentType, runtime, idOrName, prompt, cont, sessionName)
	if err != nil {
		return "", err
	}
	return r.Text, nil
}

// PromptResultContinuity is PromptContinuity returning a structured Result:
// text, or a pending question that a human must answer. Only OpenCode exposes
// questions today; other harnesses always return text (their ask mechanisms
// differ and are not yet mapped).
func (m *Manager) PromptResultContinuity(ctx context.Context, agentType, runtime, idOrName, prompt string, cont model.Continuity, sessionName string) (*Result, error) {
	// herdr owns the terminal; codex answers through herdr's agent API. OpenCode
	// under herdr runs against the pinned session of its service (see the herdr
	// entrypoint), so the same HTTP path drives it and the pane shows the turn.
	if runtime == "herdr" && agentType != "opencode" {
		out, err := m.promptHerdr(ctx, idOrName, prompt)
		if err != nil {
			return nil, err
		}
		return &Result{Text: out}, nil
	}
	switch agentType {
	case "opencode":
		return m.promptOpenCodeResult(ctx, idOrName, prompt)
	case "codex":
		out, err := m.promptCodex(ctx, idOrName, prompt)
		if err != nil {
			return nil, err
		}
		return &Result{Text: out}, nil
	case "claude":
		out, err := m.promptClaude(ctx, idOrName, prompt)
		if err != nil {
			return nil, err
		}
		return &Result{Text: out}, nil
	case "hermes":
		out, err := m.promptHermes(ctx, idOrName, prompt, cont, sessionName)
		if err != nil {
			return nil, err
		}
		return &Result{Text: out}, nil
	default:
		return nil, ErrUnsupported
	}
}

// Answer feeds a human answer back to a pending question (resume token from
// Result.Question.Resume) and resumes the turn, returning the resumed text or
// the next pending question. Only OpenCode supports answering today.
func (m *Manager) Answer(ctx context.Context, agentType, runtime, idOrName, resume, answer string) (*Result, error) {
	switch agentType {
	case "opencode":
		return m.answerOpenCode(ctx, idOrName, resume, answer)
	default:
		return nil, ErrUnsupported
	}
}
